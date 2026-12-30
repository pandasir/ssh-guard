package sshproxy

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

func batchAttrs(mode sshfx.FileMode, size uint64) sshfx.Attributes {
	var attrs sshfx.Attributes
	attrs.SetPermissions(mode | 0o600)
	attrs.SetSize(size)
	attrs.SetACModTime(1, 2)
	return attrs
}

func TestSFTPBatchUploadSourceOverlap(t *testing.T) {
	base := t.TempDir()
	seen := make(map[string]bool)
	for _, test := range []struct {
		path     string
		overlaps bool
	}{
		{"tree/one", false}, {"tree/two", false}, {"tree/one", true},
		{"tree", true}, {"tree/three", true}, {"tree-other", false},
		{"tree-other/sub/file", true}, {"tree-other-2/sub/file", false},
	} {
		if got := markUploadSource(seen, filepath.Join(base, test.path)); got != test.overlaps {
			t.Fatalf("overlap for %q = %t, want %t", test.path, got, test.overlaps)
		}
	}
}

func TestSFTPBatchPreviewWindowAndOrder(t *testing.T) {
	const count = sftpWindowSize + 3
	names := make([]string, count)
	sizes := make(map[string]uint64)
	for i := range names {
		names[i] = fmt.Sprintf("file-%d", i)
		sizes["/remote/"+names[i]] = uint64(i + 1)
	}
	for _, upload := range []bool{false, true} {
		t.Run(fmt.Sprintf("upload=%t", upload), func(t *testing.T) {
			var peer pipelinePeer
			calls := 0
			peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
				stat, ok := req.Request.(*sshfx.LStatPacket)
				if !ok || sizes[stat.Path] == 0 {
					t.Fatalf("unexpected preview request: %+v", req.Request)
				}
				calls++
				if stat.Path == "/remote/file-2" {
					return &sshfx.StatusPacket{StatusCode: sshfx.StatusPermissionDenied}
				}
				return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeRegular, sizes[stat.Path])}
			}
			client := &sftpProtocol{stream: &peer}
			plan := &SFTPBatchPlan{Upload: upload, RemoteDir: "/remote"}
			selection := append(names, names[0], "/invalid")
			if upload {
				selection = selection[:count+1]
				for _, name := range selection {
					plan.Items = append(plan.Items, SFTPBatchItem{Relative: name, Target: "/remote/" + name})
				}
				if err := plan.checkTargets(t.Context(), client, nil); err != nil {
					t.Fatal(err)
				}
			} else if err := plan.planDownloads(t.Context(), client, selection, &batchLocalRoot{name: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			if len(plan.Items) != len(selection) {
				t.Fatalf("got %d items, want %d", len(plan.Items), len(selection))
			}
			if calls != count || peer.peak != sftpWindowSize {
				t.Fatalf("LSTAT count %d, peak %d, want %d unique requests with window %d", calls, peer.peak, count, sftpWindowSize)
			}
			for i, item := range plan.Items {
				if item.Relative != selection[i] {
					t.Fatalf("unexpected item %d: %+v", i, item)
				}
				if i == 2 || i >= count {
					if item.Issue == "" || item.Conflict {
						t.Fatalf("expected issue for item %d: %+v", i, item)
					}
					continue
				}
				meta := item.sourceMeta
				if upload {
					meta = item.targetMeta
				}
				if item.Issue != "" || item.Conflict != upload || meta == nil || meta.Size() != int64(i+1) {
					t.Fatalf("out-of-order reply assigned to wrong item %d: %+v", i, item)
				}
			}
		})
	}
}

func TestSFTPBatchPreviewRejectsLostReply(t *testing.T) {
	var peer pipelinePeer
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		return &sshfx.StatusPacket{StatusCode: sshfx.StatusConnectionLost}
	}
	client := &sftpProtocol{stream: &peer}
	plan := &SFTPBatchPlan{RemoteDir: "/"}
	if err := plan.planDownloads(t.Context(), client, []string{"a", "b"}, &batchLocalRoot{name: t.TempDir()}); err == nil {
		t.Fatal("lost connection returned a partial plan")
	}
}

func TestSFTPBatchPreviewRechecksPrefetchedDirectory(t *testing.T) {
	var peer pipelinePeer
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		switch request := req.Request.(type) {
		case *sshfx.LStatPacket:
			if request.Path == "/later" && peer.closed == "first" {
				return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeSymlink, 0)}
			}
			return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeDir, 0)}
		case *sshfx.OpenDirPacket:
			if request.Path != "/first" {
				t.Fatalf("opened stale directory %q", request.Path)
			}
			return &sshfx.HandlePacket{Handle: "first"}
		case *sshfx.ReadDirPacket:
			return &sshfx.StatusPacket{StatusCode: sshfx.StatusEOF}
		}
		t.Fatalf("unexpected request %+v", req.Request)
		return nil
	}
	plan := &SFTPBatchPlan{RemoteDir: "/"}
	if err := plan.planDownloads(t.Context(), &sftpProtocol{stream: &peer}, []string{"first", "later"}, &batchLocalRoot{name: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 2 || plan.Items[0].Issue != "" || plan.Items[1].Issue == "" {
		t.Fatalf("unexpected plan: %+v", plan.Items)
	}
}

func TestSFTPBatchPreviewUsesCompleteReadDirMetadata(t *testing.T) {
	file := batchAttrs(sshfx.ModeRegular, 10)
	partial := file
	partial.ClearACModTime()
	dir := batchAttrs(sshfx.ModeDir, 0)
	link := batchAttrs(sshfx.ModeSymlink, 5)
	listing := &sshfx.NamePacket{Entries: []*sshfx.NameEntry{
		{Filename: "partial", Attrs: partial},
		{Filename: "link", Attrs: link},
		{Filename: "changed", Attrs: dir},
	}}
	for i := range 100 {
		listing.Entries = append(listing.Entries, &sshfx.NameEntry{Filename: fmt.Sprintf("f%d", i), Attrs: file})
	}
	var peer pipelinePeer
	stats := 0
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		switch request := req.Request.(type) {
		case *sshfx.LStatPacket:
			stats++
			switch request.Path {
			case "/tree":
				return &sshfx.AttrsPacket{Attrs: dir}
			case "/tree/partial":
				return &sshfx.AttrsPacket{Attrs: file}
			case "/tree/link", "/tree/changed":
				return &sshfx.AttrsPacket{Attrs: link}
			}
		case *sshfx.OpenDirPacket:
			if request.Path == "/tree" {
				return &sshfx.HandlePacket{Handle: "tree"}
			}
		case *sshfx.ReadDirPacket:
			if listing != nil {
				first := listing
				listing = nil
				return first
			}
			return &sshfx.StatusPacket{StatusCode: sshfx.StatusEOF}
		}
		t.Fatalf("unexpected preview request: %+v", req.Request)
		return nil
	}
	plan := &SFTPBatchPlan{RemoteDir: "/"}
	if err := plan.planDownloads(t.Context(), &sftpProtocol{stream: &peer}, []string{"tree"}, &batchLocalRoot{name: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if stats != 4 || len(plan.Items) != 104 {
		t.Fatalf("got %d LSTATs and %d items, want 4 and 104", stats, len(plan.Items))
	}
	if plan.Items[1].sourceMeta.ModTime().Unix() != 2 || plan.Items[2].Issue == "" || plan.Items[3].Issue == "" {
		t.Fatalf("incomplete metadata or symlink accepted: %+v", plan.Items[:4])
	}
}

func TestSFTPBatchPreviewSkipsMissingSubtree(t *testing.T) {
	plan := &SFTPBatchPlan{Upload: true}
	for _, dir := range []string{"new", "new/sub"} {
		plan.Items = append(plan.Items, SFTPBatchItem{Relative: dir, Target: "/" + dir, Directory: true})
	}
	for i := range 100 {
		name := fmt.Sprintf("new/sub/f%d", i)
		plan.Items = append(plan.Items, SFTPBatchItem{Relative: name, Target: "/" + name})
	}
	plan.Items = append(plan.Items, plan.Items[2])
	var peer pipelinePeer
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		if req.Request.(*sshfx.LStatPacket).Path != "/new" {
			t.Fatalf("unexpected query below missing directory: %+v", req.Request)
		}
		return &sshfx.StatusPacket{StatusCode: sshfx.StatusNoSuchFile}
	}
	client := &sftpProtocol{stream: &peer}
	if err := plan.checkTargets(t.Context(), client, nil); err != nil {
		t.Fatal(err)
	}
	if client.nextID != 1 || plan.Items[len(plan.Items)-1].Issue == "" {
		t.Fatalf("LSTAT count %d, missing duplicate-target issue", client.nextID)
	}
}

func TestSFTPBatchPreviewRechecksSourceAndDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths and symlinks")
	}
	remote, local := canonicalTempDir(t), canonicalTempDir(t)
	tree := filepath.Join(local, "tree")
	if err := os.Mkdir(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(tree, "file"), "original")
	live, _ := connectSFTPTest(t, sftpFixtureHandler(remote), false)
	up, err := live.PlanSFTPBatch(t.Context(), SFTPBatchSelection{RemoteDir: remote, LocalSources: []string{tree}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(remote, "tree"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(remote, "tree", "file")
	writeBatchFixture(t, target, "created later")
	results, err := live.RunSFTPBatch(t.Context(), up, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, "tree/file", BatchFailed)
	if data, err := os.ReadFile(target); err != nil || string(data) != "created later" {
		t.Fatalf("late destination overwritten: %q, %v", data, err)
	}
	down, err := live.PlanSFTPBatch(t.Context(), SFTPBatchSelection{RemoteDir: remote, RemoteNames: []string{"tree"}, LocalDestination: local})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, target+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("file.bak", target); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(tree, "file")
	results, err = live.RunSFTPBatch(t.Context(), down, map[string]bool{file: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, "tree/file", BatchFailed)
	if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
		t.Fatalf("changed remote source replaced local file: %q, %v", data, err)
	}
}

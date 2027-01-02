package sshproxy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

type agentMount struct {
	device        string
	percent, free int64
}

// POSIX df keeps the mount path in the final field. Preserve spaces in the
// path and keep rows with unavailable counters as traversal boundaries.
var agentDFRow = regexp.MustCompile("^(.+?)[ \t]+([0-9]+|-)[ \t]+([0-9]+|-)[ \t]+(-?[0-9]+|-)[ \t]+([0-9]+%|-)[ \t]+(/.*)$")

func agentMountTable(table string, inode bool) (map[string]agentMount, error) {
	header, body, ok := strings.Cut(table, "\n")
	if !ok || !validAgentDFHeader(header, inode) {
		return nil, ErrDiagnosticUnavailable
	}
	mounts := make(map[string]agentMount)
	for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		fields := agentDFRow.FindStringSubmatch(line)
		if fields == nil || !validAgentPath(fields[6]) {
			return nil, ErrDiagnosticUnavailable
		}
		mount := agentMount{device: fields[1], percent: -1}
		_, duplicate := mounts[fields[6]]
		total, totalErr := strconv.ParseInt(fields[2], 10, 64)
		used, usedErr := strconv.ParseInt(fields[3], 10, 64)
		free, freeErr := strconv.ParseInt(fields[4], 10, 64)
		percent, pctErr := strconv.ParseInt(strings.TrimSuffix(fields[5], "%"), 10, 64)
		if !duplicate && totalErr == nil && usedErr == nil && freeErr == nil && pctErr == nil &&
			total > 0 && free >= 0 && used <= total-free && percent <= 100 {
			mount.percent, mount.free = percent, free
		}
		mounts[fields[6]] = mount
	}
	return mounts, nil
}

func validAgentDFHeader(header string, inode bool) bool {
	switch strings.Join(strings.Fields(header), " ") {
	case "Filesystem Inodes IUsed IFree IUse% Mounted on", "Filesystem Inodes IUsed IFree Capacity Mounted on", "Filesystem Inodes Used Available Capacity Mounted on":
		return inode
	case "Filesystem 1024-blocks Used Available Capacity Mounted on", "Filesystem 1K-blocks Used Available Use% Mounted on", "Filesystem 1K-blocks Used Available Capacity Mounted on":
		return !inode
	}
	return false
}

func agentMountPath(mounts map[string]agentMount, target string) string {
	for path.IsAbs(target) {
		if _, ok := mounts[target]; ok {
			return target
		}
		if target == "/" {
			return ""
		}
		target = path.Dir(target)
	}
	return ""
}

func agentFilesystem(target, output string) DiagnosticResult {
	capacity, inodes, ok := strings.Cut(output, "\nFilesystem")
	if !ok || !validAgentPath(target) {
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	blocks, err := agentMountTable(capacity, false)
	if err != nil {
		return diagnosticFailure("unavailable", err)
	}
	nodes, err := agentMountTable("Filesystem"+inodes, true)
	if err != nil {
		return diagnosticFailure("unavailable", err)
	}
	mount := agentMountPath(blocks, target)
	block, node := blocks[mount], nodes[mount]
	if mount == "" || agentMountPath(nodes, target) != mount || block.device != node.device ||
		block.percent < 0 || node.percent < 0 || !AgentFactAllowed("filesystem", "inode_free", node.free) {
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	return DiagnosticResult{
		Status:        "success",
		Facts:         map[string]int64{"disk_percent": block.percent, "inode_percent": node.percent, "inode_free": node.free},
		CommandResult: CommandResult{Output: fmt.Sprintf("mount=%q disk=%d%% free_KiB=%d inode=%d%% IFree=%d", mount, block.percent, block.free, node.percent, node.free)},
	}
}

type agentSize struct {
	name  string
	bytes int64
}

type agentTree struct {
	client       *sftpProtocol
	mounts       map[string]agentMount
	remaining    int
	files, bytes int64
	sizes        []agentSize
	gaps         []string
}

func agentDirectory(ctx context.Context, p *sftpProtocol, root string, mounts map[string]agentMount) (DiagnosticResult, error) {
	mount := agentMountPath(mounts, root)
	if mount == "" || mounts[mount].percent < 0 {
		return DiagnosticResult{}, ErrDiagnosticUnavailable
	}
	tree := agentTree{client: p, mounts: mounts, remaining: agentDirectoryEntries}
	if err := tree.scan(ctx, root, nil, 0); err != nil {
		return DiagnosticResult{}, err
	}
	slices.SortFunc(tree.sizes, func(a, b agentSize) int {
		return cmp.Or(cmp.Compare(b.bytes, a.bytes), strings.Compare(a.name, b.name))
	})
	var details strings.Builder
	fmt.Fprintf(&details, "mount=%q files=%d apparent_bytes=%d gaps=%d", mount, tree.files, tree.bytes, len(tree.gaps))
	for _, entry := range tree.sizes[:min(len(tree.sizes), 12)] {
		fmt.Fprintf(&details, "\n%d B  %q", entry.bytes, entry.name)
	}
	facts := map[string]int64{"files": tree.files, "bytes": tree.bytes, "partial": 0}
	if len(tree.gaps) > 0 {
		facts["partial"] = 1
		for _, gap := range tree.gaps[:min(len(tree.gaps), 12)] {
			fmt.Fprintf(&details, "\nexcluded: %s", gap)
		}
	}
	return DiagnosticResult{Status: "success", Facts: facts, CommandResult: CommandResult{Output: details.String()}}, nil
}

func (t *agentTree) gap(name, reason string) {
	t.gaps = append(t.gaps, fmt.Sprintf("%s %q", reason, name))
}

func (t *agentTree) scan(ctx context.Context, dir string, expected fs.FileInfo, depth int) error {
	if err := verifyRemoteDirPath(t.client, dir); err != nil {
		return err
	}
	info, err := t.client.lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || expected != nil && !sameRemoteEntry(expected, info) {
		return ErrRemoteTextChanged
	}
	entries, truncated, err := t.client.list(ctx, dir, t.remaining)
	if err != nil {
		return err
	}
	t.remaining -= len(entries)
	if truncated {
		t.gap(dir, "entry limit")
	}
	seen := make(map[string]bool)
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		if ValidateRemoteEntryName(entry.Name()) != nil || !validAgentPath(name) || seen[name] {
			t.gap(dir, "invalid or duplicate entry")
			continue
		}
		seen[name] = true
		if _, mounted := t.mounts[name]; mounted {
			t.gap(name, "nested mount")
			continue
		}
		before, files := t.bytes, t.files
		switch {
		case entry.IsDir():
			if depth+1 >= agentDirectoryDepth || t.remaining == 0 {
				t.gap(name, "depth or entry limit")
				continue
			}
			if err := t.scan(ctx, name, entry, depth+1); err != nil {
				if !errors.Is(err, sshfx.StatusPermissionDenied) && !errors.Is(err, sshfx.StatusNoSuchFile) {
					return err
				}
				t.bytes, t.files = before, files
				t.gap(name, "unreadable directory")
				continue
			}
		case entry.Mode()&fs.ModeSymlink != 0:
			t.gap(name, "symlink")
			continue
		default:
			attrs, ok := entry.Sys().(*sshfx.Attributes)
			if !ok || !attrs.HasSize() || !IsRegularTransferFile(entry) || entry.Size() < 0 || entry.Size() > (1<<60)-t.bytes {
				t.gap(name, "unsupported file")
				continue
			}
			t.files++
			t.bytes += entry.Size()
		}
		if depth == 0 {
			t.sizes = append(t.sizes, agentSize{name, t.bytes - before})
		}
	}
	return verifyRemoteEntry(t.client, dir, info)
}

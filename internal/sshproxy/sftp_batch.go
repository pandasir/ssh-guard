package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	batchDirectoryLimit = 2000
	batchEntryLimit     = 10000
	batchDepthLimit     = 32
)

type SFTPBatchSelection struct {
	RemoteDir        string
	LocalSources     []string
	RemoteNames      []string
	LocalDestination string
}

type SFTPBatchPlan struct {
	Upload    bool
	RemoteDir string
	Items     []SFTPBatchItem
	Notice    string
	session   *LiveSession
	runMu     sync.Mutex
	completed bool
	results   []SFTPBatchResult
	runErr    error
}

type SFTPBatchItem struct {
	Relative  string
	Source    string
	Target    string
	Directory bool
	Conflict  bool
	Issue     string

	localRoot  *batchLocalRoot
	localPath  string
	sourceMeta fs.FileInfo
	targetMeta fs.FileInfo
}

type batchLocalRoot struct {
	name string
	meta fs.FileInfo
}

func batchRoot(name string) (*batchLocalRoot, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q 不是普通目录", abs)
	}
	return &batchLocalRoot{name: abs, meta: info}, nil
}

func (r *batchLocalRoot) open() (*os.Root, error) {
	root, err := os.OpenRoot(r.name)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	current, pathErr := os.Lstat(r.name)
	if err != nil || pathErr != nil || !current.IsDir() || !os.SameFile(info, r.meta) || !os.SameFile(current, r.meta) {
		root.Close()
		return nil, fmt.Errorf("本地目录 %q 已变化，请重新选择", r.name)
	}
	return root, nil
}

func (s *LiveSession) PlanSFTPBatch(ctx context.Context, selection SFTPBatchSelection) (*SFTPBatchPlan, error) {
	upload := len(selection.LocalSources) != 0
	if len(selection.LocalSources) > batchEntryLimit || len(selection.RemoteNames) > batchEntryLimit ||
		upload == (len(selection.RemoteNames) != 0) ||
		(!upload && selection.LocalDestination == "") {
		return nil, errors.New("批量传输必须选择同一方向且在数量限制内")
	}
	plan := &SFTPBatchPlan{Upload: upload, RemoteDir: selection.RemoteDir, session: s}
	planCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := s.withSFTP(planCtx, func(ctx context.Context, access *sftpAccess) error {
		if err := verifyRemoteDirPath(access.client, selection.RemoteDir); err != nil {
			return err
		}
		if upload {
			if err := plan.planUploads(ctx, selection.LocalSources); err != nil {
				return err
			}
			return plan.checkTargets(ctx, access.client, nil)
		}
		destination, err := batchRoot(selection.LocalDestination)
		if err != nil {
			return err
		}
		root, err := destination.open()
		if err != nil {
			return err
		}
		defer root.Close()
		if err := plan.planDownloads(ctx, access.client, selection.RemoteNames, destination); err != nil {
			return err
		}
		return plan.checkTargets(ctx, access.client, root)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func overlapBatchPaths(a, b string) bool {
	if runtime.GOOS == "windows" {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (p *SFTPBatchPlan) planUploads(ctx context.Context, paths []string) error {
	seen := make([]string, 0, len(paths))
	for _, filename := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		abs, err := filepath.Abs(filename)
		if err != nil {
			return err
		}
		name := filepath.Base(abs)
		if !p.roomForEntry() {
			break
		}
		item := SFTPBatchItem{Relative: name, Source: abs, Target: path.Join(p.RemoteDir, name)}
		if err := ValidateRemoteEntryName(name); err != nil {
			item.Issue = err.Error()
		}
		for _, prior := range seen {
			if overlapBatchPaths(prior, abs) || overlapBatchPaths(abs, prior) {
				item.Issue = "所选源目录或文件重叠"
				break
			}
		}
		seen = append(seen, abs)
		if item.Issue != "" {
			p.Items = append(p.Items, item)
			continue
		}
		if err := p.planUploadSource(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

func (p *SFTPBatchPlan) planUploadSource(ctx context.Context, top SFTPBatchItem) error {
	parent := filepath.Dir(top.Source)
	base, err := filepath.EvalSymlinks(parent)
	if err == nil {
		top.localRoot, err = batchRoot(base)
	}
	if err != nil {
		top.Issue = err.Error()
		p.Items = append(p.Items, top)
		return nil
	}
	root, err := top.localRoot.open()
	if err != nil {
		top.Issue = err.Error()
		p.Items = append(p.Items, top)
		return nil
	}
	defer root.Close()
	return p.walkSource(ctx, top.Relative, 0, func(relative string) SFTPBatchItem {
		item := SFTPBatchItem{
			Relative: relative, Source: filepath.Join(parent, filepath.FromSlash(relative)), Target: path.Join(p.RemoteDir, relative),
			localRoot: top.localRoot, localPath: filepath.FromSlash(relative),
		}
		info, err := root.Lstat(item.localPath)
		if err != nil {
			item.Issue = err.Error()
		}
		item.sourceMeta = info
		return item
	}, func(item SFTPBatchItem) ([]string, error) {
		file, err := root.Open(item.localPath)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !os.SameFile(info, item.sourceMeta) {
			return nil, errors.New("本地源目录已变化")
		}
		children, err := file.ReadDir(batchDirectoryLimit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		names := make([]string, 0, len(children))
		for _, entry := range children {
			names = append(names, entry.Name())
		}
		return names, nil
	})
}

func (p *SFTPBatchPlan) planDownloads(ctx context.Context, client *sftpProtocol, names []string, destination *batchLocalRoot) error {
	makeItem := func(relative string) SFTPBatchItem {
		item := SFTPBatchItem{Relative: relative, Source: path.Join(p.RemoteDir, relative), localRoot: destination}
		localName, err := filepath.Localize(relative)
		if err != nil || (runtime.GOOS == "windows" && badWindowsBatchName(relative)) {
			item.Issue = "目标文件系统无法使用此名称"
			return item
		}
		item.localPath = localName
		item.Target = filepath.Join(destination.name, localName)
		item.sourceMeta, err = client.lstat(item.Source)
		if err != nil {
			item.Issue = err.Error()
		}
		return item
	}
	list := func(item SFTPBatchItem) ([]string, error) {
		entries, truncated, err := client.list(ctx, item.Source, batchDirectoryLimit)
		if err != nil {
			return nil, err
		}
		if truncated {
			return nil, errors.New("远程目录超出 2000 项，未完整枚举")
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names, nil
	}
	seen := make(map[string]bool)
	for _, name := range names {
		if !p.roomForEntry() {
			break
		}
		if err := ValidateRemoteEntryName(name); err != nil || seen[name] {
			p.Items = append(p.Items, SFTPBatchItem{Relative: name, Issue: "远程选择重复或含无效文件名"})
			continue
		}
		seen[name] = true
		if err := p.walkSource(ctx, name, 0, makeItem, list); err != nil {
			return err
		}
	}
	return nil
}

func badWindowsBatchName(relative string) bool {
	for _, segment := range strings.Split(relative, "/") {
		if strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return true
		}
	}
	return false
}

func (p *SFTPBatchPlan) roomForEntry() bool {
	if p.Notice != "" {
		return false
	}
	if len(p.Items) < batchEntryLimit {
		return true
	}
	p.Notice = "达到批量传输总项数限制，部分源未列入此批次。"
	return false
}

func (p *SFTPBatchPlan) walkSource(ctx context.Context, relative string, depth int,
	makeItem func(string) SFTPBatchItem, list func(SFTPBatchItem) ([]string, error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !p.roomForEntry() {
		return nil
	}
	item := makeItem(relative)
	if item.Issue == "" {
		item.Directory = item.sourceMeta.IsDir()
		if !item.Directory && !IsRegularTransferFile(item.sourceMeta) {
			item.Issue = "不支持符号链接或特殊文件"
		}
	}
	index := len(p.Items)
	p.Items = append(p.Items, item)
	if item.Issue != "" || !item.Directory {
		return nil
	}
	if depth >= batchDepthLimit {
		p.Items[index].Issue = "达到批量传输目录深度限制"
		return nil
	}
	children, err := list(item)
	if err != nil {
		p.Items[index].Issue = err.Error()
		return nil
	}
	if len(children) > batchDirectoryLimit {
		p.Items[index].Issue = "目录超出 2000 项，未完整枚举"
		return nil
	}
	for _, name := range children {
		if !p.roomForEntry() {
			p.Items = p.Items[:index+1]
			p.Items[index].Issue = "达到总项数限制，目录未完整枚举"
			break
		}
		if err := ValidateRemoteEntryName(name); err != nil {
			p.Items = append(p.Items, SFTPBatchItem{Relative: relative + "/" + name, Issue: err.Error()})
			continue
		}
		if err := p.walkSource(ctx, path.Join(relative, name), depth+1, makeItem, list); err != nil {
			return err
		}
		if p.Notice != "" {
			p.Items = p.Items[:index+1]
			p.Items[index].Issue = "达到总项数限制，目录未完整枚举"
			break
		}
	}
	return nil
}

func (p *SFTPBatchPlan) checkTargets(ctx context.Context, remote *sftpProtocol, local *os.Root) error {
	var stat func(string) (fs.FileInfo, error)
	if p.Upload {
		stat = remote.lstat
	} else {
		stat = local.Lstat
	}
	seen := make(map[string]bool)
	blocked := make(map[string]bool)
	for i := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := &p.Items[i]
		if item.Issue != "" || ancestorBlocked(blocked, item.Relative) {
			blocked[item.Relative] = true
			if item.Issue == "" {
				item.Issue = "上级目录无法传输"
			}
			continue
		}
		key := item.Target
		if !p.Upload && (runtime.GOOS == "windows" || runtime.GOOS == "darwin") {
			key = strings.ToLower(key)
		}
		if seen[key] {
			item.Issue = "批次中存在同名目标"
			if item.Directory {
				blocked[item.Relative] = true
			}
			continue
		}
		seen[key] = true
		target := item.Target
		if !p.Upload {
			target = item.localPath
		}
		info, err := stat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			item.Issue = err.Error()
		case item.Directory && info.IsDir():
			item.targetMeta = info
		case !item.Directory && IsRegularTransferFile(info):
			item.Conflict, item.targetMeta = true, info
		default:
			item.Issue = "目标已存在且类型不兼容"
		}
		if item.Directory && item.Issue != "" {
			blocked[item.Relative] = true
		}
	}
	return nil
}

func ancestorBlocked(blocked map[string]bool, relative string) bool {
	for parent := path.Dir(relative); parent != "."; parent = path.Dir(parent) {
		if blocked[parent] {
			return true
		}
	}
	return false
}

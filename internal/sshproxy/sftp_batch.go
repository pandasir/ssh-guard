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

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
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
	// A non-nil destination binds a remote copy to both original transports.
	destination *LiveSession
	runMu       sync.Mutex
	completed   bool
	results     []SFTPBatchResult
	runErr      error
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

// Each absolute path is either selected (true) or a parent of a selection
// (false). Checking both directions takes one walk up the path, independent
// of how many files were picked before this one.
func markUploadSource(seen map[string]bool, abs string) bool {
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	_, overlaps := seen[abs]
	seen[abs] = true
	for {
		parent := filepath.Dir(abs)
		if parent == abs {
			return overlaps
		}
		if seen[parent] {
			return true
		}
		seen[parent] = false
		abs = parent
	}
}

func (p *SFTPBatchPlan) planUploads(ctx context.Context, paths []string) error {
	seen := make(map[string]bool, len(paths))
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
		if markUploadSource(seen, abs) {
			item.Issue = "所选源目录或文件重叠"
		}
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
	makeItem := func(relative string) SFTPBatchItem {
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
	}
	list := func(item SFTPBatchItem) ([]batchSource, error) {
		file, err := root.Open(item.localPath)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !os.SameFile(info, item.sourceMeta) {
			return nil, errors.New("本地源目录已变化")
		}
		names, err := file.Readdirnames(batchDirectoryLimit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if len(names) > batchDirectoryLimit {
			return nil, errors.New("目录超出 2000 项，未完整枚举")
		}
		return batchNames(names), nil
	}
	walker := batchSourceWalker{plan: p, makeItem: makeItem, list: list}
	return walker.visit(ctx, makeItem(top.Relative), 0, false)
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
		return item
	}
	return p.walkRemoteSources(ctx, client, names, makeItem)
}

func (p *SFTPBatchPlan) walkRemoteSources(ctx context.Context, client *sftpProtocol, names []string, makeItem func(string) SFTPBatchItem) error {
	list := func(item SFTPBatchItem) ([]batchSource, error) {
		entries, truncated, err := client.list(ctx, item.Source, batchDirectoryLimit)
		if err != nil {
			return nil, err
		}
		if truncated {
			return nil, errors.New("远程目录超出 2000 项，未完整枚举")
		}
		children := make([]batchSource, len(entries))
		for i, entry := range entries {
			children[i].name = entry.Name()
			// Only complete regular-file metadata can replace preview LSTAT.
			// Execution checks each file against this snapshot before copying.
			attrs, ok := entry.Sys().(*sshfx.Attributes)
			if ok && attrs.HasSize() && attrs.HasACModTime() && IsRegularTransferFile(entry) {
				children[i].info = entry
			}
		}
		return children, nil
	}
	// Avoid listing the entire parent directory for a sparse selection.
	walker := batchSourceWalker{plan: p, client: client, makeItem: makeItem, list: list}
	return walker.walk(ctx, "", batchNames(names), 0)
}

type batchSource struct {
	name string
	info fs.FileInfo
}

func batchNames(names []string) []batchSource {
	sources := make([]batchSource, len(names))
	for i, name := range names {
		sources[i].name = name
	}
	return sources
}

type batchSourceWalker struct {
	plan     *SFTPBatchPlan
	client   *sftpProtocol
	makeItem func(string) SFTPBatchItem
	list     func(SFTPBatchItem) ([]batchSource, error)
}

func statDownloadSources(ctx context.Context, client *sftpProtocol, items []SFTPBatchItem) error {
	paths := make([]string, 0, sftpWindowSize)
	pending := make([]*SFTPBatchItem, 0, sftpWindowSize)
	for i := range items {
		item := &items[i]
		if item.Issue == "" && item.sourceMeta == nil {
			paths = append(paths, item.Source)
			pending = append(pending, item)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	results, err := client.lstatBatch(ctx, paths)
	if err != nil {
		return err
	}
	for i, result := range results {
		pending[i].sourceMeta = result.info
		if result.err != nil {
			pending[i].Issue = result.err.Error()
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

func (w *batchSourceWalker) walk(ctx context.Context, parent string, sources []batchSource, depth int) error {
	var seen map[string]bool
	if depth == 0 {
		seen = make(map[string]bool)
	}
	var window [sftpWindowSize]SFTPBatchItem
	for len(sources) > 0 && w.plan.roomForEntry() {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Local metadata is read lazily. Only remote lookups benefit from a window.
		count := 1
		if w.client != nil {
			count = min(sftpWindowSize, len(sources), batchEntryLimit-len(w.plan.Items))
		}
		items := window[:count]
		for i, source := range sources[:count] {
			items[i] = w.sourceItem(parent, source, seen)
		}
		if w.client != nil {
			if err := statDownloadSources(ctx, w.client, items); err != nil {
				return err
			}
		}
		traversed := false
		for _, item := range items {
			if !w.plan.roomForEntry() {
				return nil
			}
			if err := w.visit(ctx, item, depth, traversed); err != nil {
				return err
			}
			if item.Issue == "" && item.sourceMeta.IsDir() {
				traversed = true
			}
		}
		sources = sources[count:]
	}
	return nil
}

func (w *batchSourceWalker) sourceItem(parent string, source batchSource, seen map[string]bool) SFTPBatchItem {
	name := source.name
	err := ValidateRemoteEntryName(name)
	if seen != nil {
		if err != nil || seen[name] {
			return SFTPBatchItem{Relative: name, Issue: "远程选择重复或含无效文件名"}
		}
		seen[name] = true
	} else if err != nil {
		return SFTPBatchItem{Relative: parent + "/" + name, Issue: err.Error()}
	}
	item := w.makeItem(path.Join(parent, name))
	if source.info != nil {
		item.sourceMeta = source.info
	}
	return item
}

func (w *batchSourceWalker) visit(ctx context.Context, item SFTPBatchItem, depth int, traversedSibling bool) error {
	p := w.plan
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
	// A preceding directory in this window may have taken a long time to walk.
	if traversedSibling && w.client != nil {
		fresh, err := w.client.lstatBatch(ctx, []string{item.Source})
		if err != nil {
			return err
		}
		if fresh[0].err != nil {
			p.Items[index].Issue = fresh[0].err.Error()
			return nil
		}
		if !fresh[0].info.IsDir() {
			p.Items[index].Issue = "远程源目录已变化"
			return nil
		}
	}
	children, err := w.list(item)
	if err != nil {
		if w.client != nil && w.client.err != nil {
			return w.client.err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.Items[index].Issue = err.Error()
		return nil
	}
	if err := w.walk(ctx, item.Relative, children, depth+1); err != nil {
		return err
	}
	if p.Notice != "" {
		p.Items = p.Items[:index+1]
		p.Items[index].Issue = "达到总项数限制，目录未完整枚举"
	}
	return nil
}

func (p *SFTPBatchPlan) checkTargets(ctx context.Context, remote *sftpProtocol, local *os.Root) error {
	seen := make(map[string]bool)
	blocked := make(map[string]bool)
	missing := make(map[string]bool)
	check := func(item *SFTPBatchItem, info fs.FileInfo, err error) {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if item.Directory {
				missing[item.Relative] = true
			}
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
	var pending []*SFTPBatchItem
	var paths []string
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		results, err := remote.lstatBatch(ctx, paths)
		if err != nil {
			return err
		}
		for i, result := range results {
			check(pending[i], result.info, result.err)
		}
		pending, paths = pending[:0], paths[:0]
		return nil
	}
	var parent string
	for i := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := &p.Items[i]
		// Plans are depth-first. Resolve each directory before considering any
		// of its children, even if the previous window was only partly filled.
		if dir := path.Dir(item.Relative); dir != parent || len(pending) == sftpWindowSize {
			if err := flush(); err != nil {
				return err
			}
			parent = dir
		}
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
		switch {
		case !p.Upload:
			info, err := local.Lstat(item.localPath)
			check(item, info, err)
		case missing[parent]:
			// Execution rechecks every target and only publishes without replacement.
			check(item, nil, fs.ErrNotExist)
		default:
			pending = append(pending, item)
			paths = append(paths, item.Target)
		}
	}
	return flush()
}

func ancestorBlocked(blocked map[string]bool, relative string) bool {
	for parent := path.Dir(relative); parent != "." && parent != "/"; parent = path.Dir(parent) {
		if blocked[parent] {
			return true
		}
	}
	return false
}

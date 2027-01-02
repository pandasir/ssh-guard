package desktopui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// Only the management dialog owns a decrypted document. Tasks retain the
// reviewed subset plus an opaque record version, never the original document.
type memoryFile struct {
	host                store.Host
	row                 store.HostMemory
	data                ai.HostMemory
	writable            bool
	origin              ai.MemoryMeta
	inventory, settings int64
}

type memoryDraft struct {
	task   *ai.MemoryTask
	book   *ai.Runbook
	facts  []ai.MemoryFact
	source *fleetSources
}

func (f *memoryFile) clone() ai.HostMemory {
	data := f.data
	data.Facts = slices.Clone(data.Facts)
	data.Tasks = slices.Clone(data.Tasks)
	data.Runbooks = slices.Clone(data.Runbooks)
	for i := range data.Tasks {
		t := &data.Tasks[i]
		t.Checks = slices.Clone(t.Checks)
		for j := range t.Checks {
			t.Checks[j].Facts = maps.Clone(t.Checks[j].Facts)
		}
		t.Actions = slices.Clone(t.Actions)
	}
	for i := range data.Runbooks {
		data.Runbooks[i].Steps = slices.Clone(data.Runbooks[i].Steps)
	}
	return data
}

func memoryOrigin(route []store.Host, policy string) ai.MemoryMeta {
	meta := ai.MemoryMeta{Policy: policy}
	identities := sha256.New()
	for _, h := range route {
		if h.ID <= 0 || h.KnownHostFP == "" {
			return ai.MemoryMeta{}
		}
		meta.Route = append(meta.Route, h.ID)
		meta.Groups = append(meta.Groups, h.GroupID)
		fmt.Fprintf(identities, "%d %q %d %q %q\n", h.ID, h.Address, h.Port, h.Username, h.KnownHostFP)
	}
	meta.Origin = fmt.Sprintf("%x", identities.Sum(nil))
	return meta
}

func (a *App) readMemory(host store.Host) (*memoryFile, error) {
	return a.readMemoryFile(host, false)
}

func (a *App) readMemoryFile(host store.Host, forTask bool) (*memoryFile, error) {
	if !a.unlocked || host.ID <= 0 {
		return nil, store.ErrHostMemoryUntrusted
	}
	ctx := context.Background()
	row, err := a.store.ReadHostMemory(ctx, a.vault, host)
	defer crypto.Zeroize(row.Data)
	f := &memoryFile{host: host, row: row}
	f.row.Data = nil
	if err != nil {
		return f, err
	}
	if forTask && !row.Enabled {
		return f, nil
	}
	if row.ID != 0 && (jsonv2.Unmarshal(row.Data, &f.data, jsonv2.RejectUnknownMembers(true)) != nil || f.data.Validate() != nil) {
		f.data = ai.HostMemory{}
		return f, crypto.ErrCorruptedCipher
	}
	// Local inspection and deletion stay available with AI turned off, even
	// when a formerly trusted route can no longer be resolved.
	if !a.aiEnabled || !supportsBackground(host) {
		return f, nil
	}
	inv, err := a.store.ReadRouteInventory(ctx, []int64{host.ID})
	if err != nil {
		return f, nil
	}
	route, err := inv.ResolveRoute(host.ID)
	if err != nil || !host.SameSSHRoute(route[len(route)-1]) {
		return f, nil
	}
	settings, groups, err := a.store.AISettingsForRoute(ctx, a.vault, route)
	if err != nil {
		return f, nil
	}
	policy := ai.EffectivePolicy(settings, false, route, groups)
	f.origin = memoryOrigin(route, policy)
	f.settings, f.inventory = settings.Revision, inv.Revision
	f.writable = f.origin.Origin != "" && policy != ai.Disabled
	return f, nil
}

func (a *App) memoryError(err error) string {
	var step *ai.RunbookError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, store.ErrHostMemoryTooLarge):
		return a.tr("主机记忆超过 256 KiB，请精简后保存。", "Host memory exceeds 256 KiB. Shorten or remove entries.")
	case errors.Is(err, crypto.ErrCorruptedCipher):
		return a.tr("无法读取这台主机的记忆，可清空后重新启用。", "Cannot read this host’s memory. Clear it to start over.")
	case errors.Is(err, store.ErrHostMemoryUntrusted):
		return a.tr("请先连接并核对主机密钥。", "Connect and verify the host key first.")
	case errors.Is(err, ai.ErrSensitive):
		return a.tr("请移除敏感内容、命令或原文。", "Remove credentials, commands or raw text.")
	case errors.As(err, &step):
		return a.trf("请检查第 %d 步的条件和前置步骤。", "Check conditions and dependencies for step %d.", step.Step)
	case errors.Is(err, ai.ErrRunbook):
		return a.tr("请核对流程和目录引用。", "Check the runbook and directory reference.")
	case errors.Is(err, ai.ErrMemory), errors.Is(err, store.ErrHostMemoryInvalid):
		return a.tr("请核对字段、长度和目录格式。", "Check fields, lengths and directory format.")
	case errors.Is(err, store.ErrAISettingsChanged):
		return a.tr("请核对原来源、当前路由和模型限制。", "Check the original source, current route and model policy.")
	default:
		return a.tr("记忆或连接已变化，请重新打开。", "Memory or connection changed. Reopen to review.")
	}
}

// Identity, policy and validation results are derived locally. A note may
// correct an interpretation but cannot rewrite a previous check or receipt.
func (f *memoryFile) prepare(next *ai.HostMemory, draft *memoryDraft, canEdit bool) error {
	facts := make(map[string]ai.MemoryFact)
	tasks := make(map[string]ai.MemoryTask)
	books := make(map[string]ai.Runbook)
	for _, x := range f.data.Facts {
		facts[x.ID] = x
	}
	for _, x := range f.data.Tasks {
		tasks[x.ID] = x
	}
	for _, x := range f.data.Runbooks {
		books[x.ID] = x
	}
	now := time.Now().UTC()
	stamp := func(meta *ai.MemoryMeta, old ai.MemoryMeta, source string) {
		project := meta.Project
		if old.ID == "" {
			old = f.origin
			old.ID, old.Source = rand.Text(), source
		}
		old.Project, old.At = project, now
		old.Revision++
		if f.origin.Policy == ai.LocalOnly {
			old.Policy = ai.LocalOnly
		}
		*meta = old
	}
	for i := range next.Facts {
		x := &next.Facts[i]
		old, exists := facts[x.ID]
		if exists && reflect.DeepEqual(old, *x) {
			continue
		}
		if !canEdit || (!exists && x.ID != "") {
			return store.ErrHostMemoryChanged
		}
		source := "manual"
		if draft != nil && draft.task != nil {
			source = draft.task.Source
		}
		stamp(&x.MemoryMeta, old.MemoryMeta, source)
	}
	for i := range next.Tasks {
		x := &next.Tasks[i]
		old, exists := tasks[x.ID]
		if exists && reflect.DeepEqual(old, *x) {
			continue
		}
		if !canEdit {
			return store.ErrHostMemoryChanged
		}
		base := &old
		if !exists {
			if draft == nil || draft.task == nil || x.ID != draft.task.ID {
				return ai.ErrMemory
			}
			base = draft.task
		}
		if x.Verification != base.Verification || !memorySubset(x.Checks, base.Checks) || !memorySubset(x.Actions, base.Actions) {
			return ai.ErrMemory
		}
		stamp(&x.MemoryMeta, old.MemoryMeta, base.Source)
	}
	for i := range next.Runbooks {
		x := &next.Runbooks[i]
		old, exists := books[x.ID]
		if exists && reflect.DeepEqual(old, *x) {
			continue
		}
		if !canEdit {
			return store.ErrHostMemoryChanged
		}
		source := "runbook"
		if !exists {
			if task, ok := tasks[x.ID]; ok {
				old.MemoryMeta = task.MemoryMeta
				old.ID, old.Revision, old.Source = rand.Text(), 0, "task"
			} else if draft != nil && draft.book != nil && draft.book.ID == x.ID {
				source = draft.book.Source
			} else if x.ID != "" {
				return ai.ErrRunbook
			}
		}
		if x.DirectoryID != "" && !slices.ContainsFunc(next.Facts, func(fact ai.MemoryFact) bool { return fact.ID == x.DirectoryID && fact.Kind == "directory" }) {
			return ai.ErrRunbook
		}
		stamp(&x.MemoryMeta, old.MemoryMeta, source)
	}
	return next.Validate()
}

func memorySubset[T any](selected, original []T) bool {
	for _, item := range selected {
		i := slices.IndexFunc(original, func(source T) bool { return reflect.DeepEqual(item, source) })
		if i < 0 {
			return false
		}
		original = original[i+1:]
	}
	return true
}

func (a *App) saveMemory(f *memoryFile, draft *memoryDraft, next ai.HostMemory, enabled bool) error {
	if !a.unlocked || f == nil {
		return store.ErrHostMemoryChanged
	}
	ctx := context.Background()
	old := f.row
	enabling := enabled && !old.Enabled
	canEdit := enabled && f.writable && a.aiEnabled && (old.Enabled || old.ID == 0 && draft != nil)
	if enabling && (!a.aiEnabled || !f.writable) {
		return store.ErrAISettingsChanged
	}
	if draft != nil && draft.source != nil && (len(draft.source.live) != 1 || draft.source.live[0].host.ID != f.host.ID || !a.fleetAttemptCurrent(draft.source.live[0]) || a.verifyFleetSources(ctx, draft.source) != nil) {
		return store.ErrHostMemoryChanged
	}
	if enabled && (canEdit || enabling) {
		old.ExpectedAIRevision, old.ExpectedInventoryRevision = &f.settings, &f.inventory
	}
	if err := f.prepare(&next, draft, canEdit); err != nil {
		return err
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	defer crypto.Zeroize(data)
	row, err := a.store.WriteHostMemory(ctx, a.vault, old, enabled, data)
	if err != nil {
		return err
	}
	crypto.Zeroize(row.Data)
	row.Data = nil
	f.row, f.data = row, next
	a.touchActivity()
	a.invalidateMemory(f.host.ID)
	return nil
}

func (a *App) clearMemory(f *memoryFile) error {
	if !a.unlocked || f == nil {
		return store.ErrHostMemoryChanged
	}
	if err := a.store.ClearHostMemory(context.Background(), a.vault, f.row); err != nil {
		return err
	}
	a.invalidateMemory(f.host.ID)
	host := f.host
	*f = memoryFile{host: host}
	fresh, err := a.readMemory(host)
	if err == nil {
		*f = *fresh
	}
	return err
}

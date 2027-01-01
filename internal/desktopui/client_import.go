package desktopui

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ssh-guard/internal/sshconfig"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var clientFormats = []string{
	"Xshell (.xsh, .xts)", "FinalShell (.json)", "SecureCRT (.ini)", "PuTTY (.reg)",
	"MobaXterm (.mxtsessions, .ini)", "Tabby (.yaml, .yml)", "WindTerm (.wts, terminal/user.sessions)",
}

func (a *App) openClientImport() {
	if !a.unlocked || a.hostImport != nil {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.hostImport = &hostImportState{open: true, client: clientFormats[0]}
}

func (a *App) renderClientPicker(c *ui.Context, state *hostImportState) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Box(c).Grow(1).Children(func() {
			tip := a.tr("导入名称、地址、端口、用户名和分组。凭据需另行配置。", "Import names, addresses, ports, usernames and groups. Set credentials separately.")
			if ui.Select(c.Key("format"), &state.client, clientFormats).Tooltip(tip).Changed() {
				state.rows, state.skippedFiles, state.err = nil, 0, ""
			}
		})
		if subtleButton(c, a.tr("选择文件…", "Choose Files..."), 5, 9).Clicked() {
			a.pickClientFiles(state, false)
		}
		if subtleButton(c, a.tr("选择文件夹…", "Choose Folder..."), 5, 9).Clicked() {
			a.pickClientFiles(state, true)
		}
	})
}

func (a *App) pickClientFiles(state *hostImportState, directory bool) {
	if a.hostImport != state || state.busy || !a.unlocked {
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	state.busy, state.cancel, state.err = true, cancel, ""
	client, _, _ := strings.Cut(state.client, " ")
	options := mygo.OpenDialogOptions{Parent: a.win, Title: a.trf("选择 %s 配置", "Select %s Configuration", client), Directory: directory, Multiple: !directory, ShowHiddenFiles: true}
	go func() {
		defer cancel()
		paths, err := mygo.Dialog.Open(options)
		var profiles []sshconfig.Profile
		var skipped int
		if err == nil && len(paths) > 0 && ctx.Err() == nil {
			profiles, skipped, err = a.previewClientFiles(ctx, client, paths)
		}
		a.runUI(func() {
			if a.hostImport != state || !a.unlocked {
				return
			}
			state.busy, state.cancel = false, nil
			if err != nil {
				state.rows, state.skippedFiles = nil, 0
				state.err = a.tr("无法读取配置，请检查所选文件。", "Could not read the selected configuration.")
				if errors.Is(err, sshconfig.ErrClientImportLimit) {
					state.err = a.tr("单次最多导入 2,000 台主机、2,000 个压缩包条目和 32 MiB 解压后配置。", "Import up to 2,000 hosts, 2,000 archive entries and 32 MiB of expanded configuration at a time.")
				}
				return
			}
			if len(paths) > 0 {
				state.skippedFiles = skipped
				state.setProfiles(profiles)
			}
		})
	}()
}

// Read only regular files of the selected format. Nested directories in a
// session export become groups. Never follow symlinks while walking a tree.
func (a *App) previewClientFiles(ctx context.Context, client string, paths []string) ([]sshconfig.Profile, int, error) {
	hosts, err := a.store.ListHosts()
	if err != nil {
		return nil, 0, err
	}
	remaining := int64(sshconfig.MaxClientImportBytes)
	var batch sshconfig.ClientBatch
	var profiles []sshconfig.Profile
	skipped := 0
	for _, root := range paths {
		if strings.HasPrefix(root, "\\\\") {
			return nil, 0, os.ErrInvalid
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				skipped++
				return nil
			}
			if !entry.Type().IsRegular() || path != root && !sshconfig.ClientFileMatches(client, entry.Name()) {
				return nil
			}
			file, err := openImportRegular(path)
			if err != nil {
				skipped++
				return nil
			}
			if client == "PuTTY" && path != root {
				match, err := sshconfig.PuTTYSessionFile(entry.Name(), file)
				if !match {
					file.Close()
					if err != nil {
						skipped++
					}
					return nil
				}
			}
			data, err := io.ReadAll(io.LimitReader(file, remaining+1))
			file.Close()
			remaining -= int64(len(data))
			if remaining < 0 {
				clear(data)
				return sshconfig.ErrClientImportLimit
			}
			if err != nil {
				clear(data)
				skipped++
				return nil
			}
			items, ignored, err := batch.Parse(ctx, client, entry.Name(), data)
			clear(data)
			skipped += ignored
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, sshconfig.ErrClientImportLimit) {
				return err
			}
			if err != nil {
				skipped++
				return nil
			}
			if len(profiles)+len(items) > 2000 {
				return sshconfig.ErrClientImportLimit
			}
			if path != root {
				group, err := filepath.Rel(root, filepath.Dir(path))
				if err != nil {
					return err
				}
				if client == "WindTerm" && strings.EqualFold(entry.Name(), "user.sessions") && strings.EqualFold(filepath.Base(group), "terminal") {
					group = filepath.Dir(group)
				}
				if group != "." {
					for i := range items {
						items[i].GroupPath = strings.TrimSuffix(filepath.ToSlash(group)+"/"+items[i].GroupPath, "/")
					}
				}
			}
			profiles = append(profiles, items...)
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
	}
	sshconfig.CheckClientProfiles(profiles, sshconfig.PreviewOptions{Hosts: hosts, Username: importUsername()})
	return profiles, skipped, nil
}

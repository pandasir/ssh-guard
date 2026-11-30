package desktopui

import (
	"fmt"
	"slices"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func (a *App) renderJumpChain(c *ui.Context, form *hostFormState) {
	var choices []store.HostLabel
	names := make(map[int64]string, len(a.hosts))
	for _, host := range a.hosts {
		name := fmt.Sprintf("%s · %s", host.Name, formatHostEndpoint(host))
		names[host.ID] = name
		if host.ID != form.editingID && !slices.Contains(form.jumpIDs, host.ID) {
			choices = append(choices, store.HostLabel{ID: host.ID, Name: fmt.Sprintf("#%d %s", host.ID, name)})
		}
	}
	if len(choices) == 0 && len(form.jumpIDs) == 0 {
		return
	}
	ui.Field(c, "跳板机（按连接顺序）", func() {
		ui.Column(c).Gap(5).Children(func() {
			swapA, swapB, removeIdx := -1, -1, -1
			for i, id := range form.jumpIDs {
				idx := i
				ui.Row(c.Key(id)).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, names[id]).Grow(1).SingleLine()
					if subtleButton(c, "上移", 3, 8).Disabled(idx == 0).Clicked() {
						swapA, swapB = idx, idx-1
					}
					if subtleButton(c, "下移", 3, 8).Disabled(idx == len(form.jumpIDs)-1).Clicked() {
						swapA, swapB = idx, idx+1
					}
					if subtleButton(c, "移除", 3, 8).Clicked() {
						removeIdx = idx
					}
				})
			}
			if swapA >= 0 && swapB >= 0 && swapA < len(form.jumpIDs) && swapB < len(form.jumpIDs) {
				form.jumpIDs[swapA], form.jumpIDs[swapB] = form.jumpIDs[swapB], form.jumpIDs[swapA]
			}
			if removeIdx >= 0 && removeIdx < len(form.jumpIDs) {
				form.jumpIDs = slices.Delete(form.jumpIDs, removeIdx, removeIdx+1)
			}
			if len(choices) > 0 && labelPicker(c.Key("host-add-jump"), &form.addJumpID, []store.HostLabel{{Name: "添加已保存的跳板"}}, choices) && form.addJumpID != 0 {
				form.jumpIDs = append(form.jumpIDs, form.addJumpID)
				form.addJumpID = 0
				form.confirmDirect = false
			}
		})
	})
}

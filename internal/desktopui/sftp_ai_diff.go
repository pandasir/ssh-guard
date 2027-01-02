package desktopui

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

type sftpAIDiff struct {
	view     codeeditor.DiffState
	edits    []codeeditor.Edit
	selected []bool
}

func newSFTPAIDiff(original, replacement string) *sftpAIDiff {
	d := &sftpAIDiff{view: codeeditor.DiffState{
		Old: codeeditor.NewBuffer(original), New: codeeditor.NewBuffer(replacement),
		Layout: codeeditor.DiffUnified, Indicators: codeeditor.DiffClassic, Wrap: true,
	}}
	// A read-only DiffState compares lines including their terminators. The
	// exclusive end of a hunk on the final unterminated line is EOF.
	offset := func(text codeeditor.Snapshot, line int) int {
		if line >= text.LineCount() {
			return text.Len()
		}
		return text.LineStart(line)
	}
	old, next := d.view.Old.Snapshot(), d.view.New.Snapshot()
	for i, h := range d.view.Hunks() {
		d.edits = append(d.edits, codeeditor.Edit{
			Start: offset(old, h.OldStart), End: offset(old, h.OldEnd),
			Text: next.Slice(offset(next, h.NewStart), offset(next, h.NewEnd)),
		})
		annotation := codeeditor.DiffAnnotation{Side: codeeditor.DiffNew, Line: h.NewEnd - 1, Height: 30, Key: i}
		if h.NewStart == h.NewEnd {
			annotation.Side, annotation.Line = codeeditor.DiffOld, h.OldEnd-1
		}
		d.view.Annotations = append(d.view.Annotations, annotation)
	}
	d.selected = make([]bool, len(d.edits))
	return d
}

func (d *sftpAIDiff) clear() {
	d.view.Old.Reset("")
	d.view.New.Reset("")
	d.view.RenderAnnotation = nil
	clear(d.edits)
}

func (d *sftpAIDiff) render(c *ui.Context, a *App, height float32) {
	d.view.RenderAnnotation = func(c *ui.Context, annotation codeeditor.DiffAnnotation) {
		i := annotation.Key.(int)
		ui.Row(c).Padding(4, 10).Children(func() {
			ui.Checkbox(c.Key(i), &d.selected[i], a.tr("采纳此处", "Accept change")).
				Label(a.trf("采纳第 %d 处", "Accept change %d", i+1))
		})
	}
	codeeditor.DiffView(c.Key(d), &d.view).FillWidth().Height(height)
}

func (d *sftpAIDiff) apply(content *codeeditor.Buffer, sel codeeditor.Selection, version uint64) bool {
	if content.Version() != version || content.Slice(sel.Start(), sel.End()) != d.view.Old.String() {
		return false
	}
	var edits []codeeditor.Edit
	for i, edit := range d.edits {
		if !d.selected[i] {
			continue
		}
		edit.Start += sel.Start()
		edit.End += sel.Start()
		if edit.Start < sel.Start() || edit.End > sel.End() || edit.End < edit.Start {
			return false
		}
		edits = append(edits, edit)
	}
	if len(edits) == 0 {
		return false
	}
	// Buffer.Edit keeps per-line endings. Test the exact bytes an explicit
	// save would write on a private copy, including CRLF and mixed endings.
	var before strings.Builder
	if _, err := content.WriteTo(&before); err != nil {
		return false
	}
	candidate := codeeditor.NewBuffer(before.String())
	candidate.Edit(edits...)
	var result bytes.Buffer
	n, err := candidate.WriteTo(&result)
	defer clear(result.Bytes())
	if err != nil || n > sshproxy.MaxRemoteTextBytes || !utf8.Valid(result.Bytes()) || bytes.IndexFunc(result.Bytes(), func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r'
	}) >= 0 {
		return false
	}
	content.Edit(edits...)
	return true
}

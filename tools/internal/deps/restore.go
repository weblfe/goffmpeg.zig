package deps

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/allyourcodebase/ffmpeg/tools/internal/zon"
)

// Restore 根据 build.zig.zon.json 把清单恢复成原始状态。
//
// 恢复方式是用状态里保存的 original_entry（依赖结构体的完整原文）替换当前
// 依赖的值，因此不会丢失注释或格式。
//
// Restore reverts manifests using the original_entry text recorded in
// build.zig.zon.json, so comments and formatting are preserved exactly.
func Restore(opt Options) error {
	if err := opt.Normalize(); err != nil {
		return err
	}
	if !StateExists(opt.StatePath()) {
		return fmt.Errorf("state file not found: %s", opt.StatePath())
	}
	st, err := LoadState(opt.StatePath())
	if err != nil {
		return err
	}

	restored := 0
	for _, rel := range st.ManifestNames() {
		ms := st.Manifests[rel]
		if ms == nil || len(ms.Dependencies) == 0 {
			continue
		}
		abs := filepath.Join(opt.Root, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			if os.IsNotExist(err) {
				opt.Logger.Printf("skip missing manifest: %s", rel)
				continue
			}
			return err
		}

		doc, err := zon.Parse(string(data))
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		depsField := doc.Field("dependencies")
		if depsField == nil {
			continue
		}
		depsStruct, err := doc.StructAt(depsField.ValueStart)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}

		var edits []zon.Edit
		for _, f := range depsStruct.Fields {
			sd := ms.Dependencies[f.Name]
			if sd == nil || sd.OriginalEntry == "" {
				continue
			}
			start, end := doc.ValueSpan(f)
			edits = append(edits, zon.Edit{
				Start:       start,
				End:         end,
				Replacement: sd.OriginalEntry,
			})
			opt.Logger.Printf("restore %s: %s", rel, f.Name)
		}
		if len(edits) == 0 {
			continue
		}
		newSrc, err := zon.ApplyEdits(string(data), edits)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if err := writeFileAtomic(abs, []byte(newSrc)); err != nil {
			return err
		}
		restored++
	}

	opt.Logger.Printf("restored %d manifest(s) from %s", restored, opt.StatePath())
	return nil
}

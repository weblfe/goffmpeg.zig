package deps

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/allyourcodebase/ffmpeg/tools/internal/zon"
)

// List 打印当前项目依赖的本地化情况。
// List prints the localization status of the project dependencies.
func List(opt Options) error {
	if err := opt.Normalize(); err != nil {
		return err
	}

	// 优先读取状态文件，可以展示原始 URL 与本地路径的对应关系。
	// Prefer the state file: it maps original URLs to local paths.
	if StateExists(opt.StatePath()) {
		st, err := LoadState(opt.StatePath())
		if err != nil {
			return err
		}
		for _, rel := range st.ManifestNames() {
			ms := st.Manifests[rel]
			if ms == nil || len(ms.Dependencies) == 0 {
				continue
			}
			fmt.Printf("manifest: %s\n", rel)
			names := make([]string, 0, len(ms.Dependencies))
			for name := range ms.Dependencies {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				sd := ms.Dependencies[name]
				lazy := ""
				if sd.Lazy {
					lazy = " (lazy)"
				}
				fmt.Printf("  %-16s %-8s %-10s %s%s\n",
					name, sd.Kind, sd.LocalPath, shortURL(sd.OriginalURL), lazy)
			}
		}
		if len(st.Generate) > 0 {
			fmt.Println("generate:")
			for _, g := range st.Generate {
				version := ""
				if g.Version != "" {
					version = "@" + g.Version
				}
				fmt.Printf("  %-16s %s\n", g.Name+version, g.Dir)
			}
		}
		return nil
	}

	// 没有状态文件时，直接解析根清单，显示远程/本地状态。
	// Without a state file, parse the root manifest and show remote/local status.
	data, err := os.ReadFile(opt.ZonPath())
	if err != nil {
		return err
	}
	doc, err := zon.Parse(string(data))
	if err != nil {
		return err
	}
	depsField := doc.Field("dependencies")
	if depsField == nil {
		fmt.Println("no dependencies")
		return nil
	}
	depsStruct, err := doc.StructAt(depsField.ValueStart)
	if err != nil {
		return err
	}
	fmt.Printf("manifest: %s\n", filepath.ToSlash(opt.ZonName))
	for _, f := range depsStruct.Fields {
		info, err := inspectDep(doc, f)
		if err != nil {
			return err
		}
		state := "local"
		target := info.Path
		if isGitURL(info.URL) {
			state = "git"
			target = filepath.ToSlash(filepath.Join(opt.DepsDir, f.Name))
		} else if isHTTPURL(info.URL) {
			state = "archive"
			target = filepath.ToSlash(filepath.Join(opt.DepsDir, f.Name+archiveExt(info.URL)))
		} else if info.URL != "" {
			target = info.URL
		}
		fmt.Printf("  %-16s %-8s %s\n", f.Name, state, target)
	}
	return nil
}

func shortURL(u string) string {
	if len(u) <= 64 {
		return u
	}
	return u[:61] + "..."
}

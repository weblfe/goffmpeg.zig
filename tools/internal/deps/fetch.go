package deps

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/allyourcodebase/ffmpeg/tools/internal/zon"
)

// engine 保存一次递归本地化过程的状态。
// engine holds the state of one recursive localization run.
type engine struct {
	opt     Options
	st      *State
	client  *http.Client
	visited map[string]bool
	queue   []string
	fetched int
	skipped int
	rewrote int
}

// Fetch 是工具的入口：从根 build.zig.zon 开始，递归地把所有网络依赖本地化。
//
// 处理顺序 / processing order:
//  1. 解析清单，找出 .dependencies；
//  2. git+... 依赖：克隆到 <manifest>/deps/<name>，改写为 .path；
//  3. http(s) 依赖：下载到 <manifest>/deps/<name><ext>，改写为本地 url；
//  4. 对克隆下来的依赖递归处理它自己的 build.zig.zon。
//
// Fetch walks manifests recursively and localizes every network dependency.
func Fetch(ctx context.Context, opt Options) error {
	if err := opt.Normalize(); err != nil {
		return err
	}

	st, err := LoadState(opt.StatePath())
	if err != nil {
		return err
	}
	st.Version = 1
	st.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	st.ProjectRoot = opt.Root

	client, err := newHTTPClient(opt.Proxy, opt.Timeout)
	if err != nil {
		return err
	}

	e := &engine{
		opt:     opt,
		st:      st,
		client:  client,
		visited: map[string]bool{},
		queue:   []string{opt.ZonPath()},
	}
	if err := e.run(ctx); err != nil {
		return err
	}

	if opt.DryRun {
		opt.Logger.Printf("dry-run: fetched=%d skipped=%d rewritten=%d (nothing written)",
			e.fetched, e.skipped, e.rewrote)
		return nil
	}

	st.Finalize(filepath.ToSlash(opt.ZonName))
	if err := SaveState(opt.StatePath(), st); err != nil {
		return err
	}
	opt.Logger.Printf("done: fetched=%d skipped=%d rewritten_manifests=%d",
		e.fetched, e.skipped, e.rewrote)
	opt.Logger.Printf("state: %s", opt.StatePath())
	return nil
}

// run 使用队列 + visited 集合遍历所有清单，避免循环依赖导致死循环。
// run walks all manifests with a queue and a visited set to avoid cycles.
func (e *engine) run(ctx context.Context) error {
	for len(e.queue) > 0 {
		manifest := e.queue[0]
		e.queue = e.queue[1:]

		abs, err := filepath.Abs(manifest)
		if err != nil {
			return err
		}
		if e.visited[abs] {
			continue
		}
		e.visited[abs] = true

		if err := e.processManifest(ctx, abs); err != nil {
			return err
		}
	}
	return nil
}

// processManifest 解析并改写单个清单。
// processManifest parses and rewrites a single manifest.
func (e *engine) processManifest(ctx context.Context, abs string) error {
	data, err := os.ReadFile(abs)
	if err != nil {
		if os.IsNotExist(err) {
			e.opt.Logger.Printf("skip missing manifest: %s", relSlash(e.opt.Root, abs))
			return nil
		}
		return err
	}

	relManifest := relSlash(e.opt.Root, abs)
	doc, err := zon.Parse(string(data))
	if err != nil {
		return fmt.Errorf("%s: %w", relManifest, err)
	}

	depsField := doc.Field("dependencies")
	if depsField == nil {
		return nil
	}
	depsStruct, err := doc.StructAt(depsField.ValueStart)
	if err != nil {
		return fmt.Errorf("%s: parse .dependencies: %w", relManifest, err)
	}

	ms := e.st.Manifest(relManifest)
	edits := make([]zon.Edit, 0, len(depsStruct.Fields)*2)
	manifestDir := filepath.Dir(abs)

	for _, f := range depsStruct.Fields {
		info, err := inspectDep(doc, f)
		if err != nil {
			return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
		}

		// 已经是本地 path 依赖：若目标里还有清单，继续递归处理。
		// Already a path dependency: recurse if the target has its own manifest.
		if info.Path != "" {
			target := filepath.Join(manifestDir, filepath.FromSlash(info.Path))
			inside := withinRoot(e.opt.Root, target)

			// -force 时，如果状态里有原始 git URL，则重新克隆。
			// With -force, re-clone when the state still knows the original URL.
			if sd := ms.Dependencies[f.Name]; sd != nil && sd.Kind == "git" && e.opt.Force && inside {
				if repo, ref, err := parseGitURL(sd.OriginalURL); err == nil {
					if e.opt.DryRun {
						e.opt.Logger.Printf("[dry-run] would re-clone %s -> %s", repo, sd.PathFromRoot)
					} else if err := cloneGit(ctx, repo, ref, target, e.opt); err != nil {
						return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
					}
				}
			}

			if inside && dirHasManifest(target) {
				e.queue = append(e.queue, filepath.Join(target, "build.zig.zon"))
			} else if !inside {
				e.opt.Logger.Printf("skip manifest outside project root: %s", target)
			}
			e.skipped++
			continue
		}
		if info.URL == "" {
			e.skipped++
			continue
		}

		switch {
		case isGitURL(info.URL):
			repo, ref, err := parseGitURL(info.URL)
			if err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}

			dest := filepath.Join(manifestDir, filepath.FromSlash(e.opt.DepsDir), f.Name)
			localRel := filepath.ToSlash(filepath.Join(e.opt.DepsDir, f.Name))
			sd := &StateDep{
				Kind:          "git",
				OriginalURL:   info.URL,
				OriginalHash:  info.Hash,
				OriginalEntry: info.Raw,
				LocalPath:     localRel,
				PathFromRoot:  relSlash(e.opt.Root, dest),
				Repo:          repo,
				Ref:           ref,
				Lazy:          info.Lazy,
			}
			ms.Dependencies[f.Name] = sd
			e.fetched++

			if e.opt.DryRun {
				e.opt.Logger.Printf("[dry-run] %s: git %s (%s) -> %s",
					f.Name, repo, shortRef(ref), sd.PathFromRoot)
				continue
			}

			if info.URLField == nil {
				return fmt.Errorf("%s: dependency %q has no url field", relManifest, f.Name)
			}
			if err := cloneGit(ctx, repo, ref, dest, e.opt); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}

			// url -> path，并把值改成相对清单的 deps 目录。
			// url -> path, pointing at the deps directory relative to this manifest.
			edits = append(edits, doc.EditReplaceName(*info.URLField, "path"))
			valueEdit, err := doc.EditReplaceString(*info.URLField, localRel)
			if err != nil {
				return err
			}
			edits = append(edits, valueEdit)
			// path 依赖不需要 hash，删掉避免歧义。
			// Path dependencies do not need a hash; drop it to avoid ambiguity.
			if info.HashField != nil {
				edits = append(edits, doc.EditRemoveField(string(data), *info.HashField))
			}

			if dirHasManifest(dest) {
				e.queue = append(e.queue, filepath.Join(dest, "build.zig.zon"))
			}

		case isHTTPURL(info.URL):
			ext := archiveExt(info.URL)
			fileName := f.Name + ext
			dest := filepath.Join(manifestDir, filepath.FromSlash(e.opt.DepsDir), fileName)
			localRel := filepath.ToSlash(filepath.Join(e.opt.DepsDir, fileName))
			sd := &StateDep{
				Kind:          "archive",
				OriginalURL:   info.URL,
				OriginalHash:  info.Hash,
				OriginalEntry: info.Raw,
				LocalPath:     localRel,
				PathFromRoot:  relSlash(e.opt.Root, dest),
				Lazy:          info.Lazy,
			}
			ms.Dependencies[f.Name] = sd
			e.fetched++

			if e.opt.DryRun {
				e.opt.Logger.Printf("[dry-run] %s: archive -> %s", f.Name, sd.PathFromRoot)
				continue
			}

			if info.URLField == nil {
				return fmt.Errorf("%s: dependency %q has no url field", relManifest, f.Name)
			}
			if err := downloadFile(ctx, e.client, info.URL, dest, e.opt.Force, e.opt.Logger, sd.PathFromRoot); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}
			valueEdit, err := doc.EditReplaceString(*info.URLField, localRel)
			if err != nil {
				return err
			}
			edits = append(edits, valueEdit)

		default:
			// 已经是本地文件路径（如 deps/libmp3lame.tar.gz）。
			// Already a local file path. With -force, re-download if the state
			// still knows the original archive URL.
			if sd := ms.Dependencies[f.Name]; sd != nil && sd.Kind == "archive" && e.opt.Force && isHTTPURL(sd.OriginalURL) {
				dest := filepath.Join(manifestDir, filepath.FromSlash(info.URL))
				if e.opt.DryRun {
					e.opt.Logger.Printf("[dry-run] would re-download %s -> %s", sd.OriginalURL, dest)
				} else if err := downloadFile(ctx, e.client, sd.OriginalURL, dest, true, e.opt.Logger, relSlash(e.opt.Root, dest)); err != nil {
					return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
				}
			}
			e.skipped++
		}
	}

	if len(edits) > 0 && !e.opt.DryRun {
		newSrc, err := zon.ApplyEdits(string(data), edits)
		if err != nil {
			return fmt.Errorf("%s: %w", relManifest, err)
		}
		if err := writeFileAtomic(abs, []byte(newSrc)); err != nil {
			return err
		}
		e.rewrote++
		e.opt.Logger.Printf("rewrote %s", relManifest)
	}
	return nil
}

// depInfo 是一个依赖条目解析后的视图。
// depInfo is the parsed view of one dependency entry.
type depInfo struct {
	Name      string
	URL       string
	Hash      string
	Path      string
	Lazy      bool
	Raw       string
	URLField  *zon.Field
	HashField *zon.Field
	PathField *zon.Field
}

// inspectDep 读取依赖结构体里的 url/hash/path/lazy 字段。
// inspectDep extracts url/hash/path/lazy from a dependency struct.
func inspectDep(doc *zon.Document, f zon.Field) (*depInfo, error) {
	s, err := doc.StructAt(f.ValueStart)
	if err != nil {
		return nil, err
	}
	info := &depInfo{Name: f.Name, Raw: doc.RawValue(f)}
	for i := range s.Fields {
		sf := &s.Fields[i]
		switch sf.Name {
		case "url":
			info.URLField = sf
			v, err := zon.Unquote(doc.RawValue(*sf))
			if err != nil {
				return nil, err
			}
			info.URL = v
		case "hash":
			info.HashField = sf
			if v, err := zon.Unquote(doc.RawValue(*sf)); err == nil {
				info.Hash = v
			}
		case "path":
			info.PathField = sf
			if v, err := zon.Unquote(doc.RawValue(*sf)); err == nil {
				info.Path = v
			}
		case "lazy":
			t := doc.Tokens[sf.ValueStart]
			info.Lazy = t.Text == "true"
		}
	}
	return info, nil
}

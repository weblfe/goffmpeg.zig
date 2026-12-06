package deps

import (
	"context"
	"crypto/sha1"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

	// canonical 记录“同一来源”的依赖统一放在哪个目录；destUsed 记录已被占用
	// 的目录。Zig 会把同名同版本但路径不同的 path 依赖视为 hash 冲突，因此
	// 所有清单必须指向完全相同的目录。
	//
	// canonical maps an origin to one canonical directory; destUsed guards
	// collisions. Zig rejects same-name/version path deps at different paths.
	canonical map[string]string
	destUsed  map[string]bool

	// 需要在依赖下载/解包后按名字生成 Zig 包的参数。
	// Generation specs resolved after a dependency is localized, keyed by name.
	genByName map[string]GenSpec
	genFinal  map[string]GenSpec
	genSeen   map[string]bool

	// 记录每个依赖来源在上次运行中使用的目录，保证同一依赖在不同清单中
	// 复用同一个本地目录，避免 Zig 报 contradictory hash。
	//
	// originDirs maps a dependency origin to the directory used previously, so
	// the same package always resolves to one directory across manifests.
	originDirs map[string]string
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
	st.ProjectRoot = relToCwd(opt.Root)

	// 显式 -gen 会覆盖状态文件中的记录；未显式传入时沿用上次记录，
	// 这样后续 fetch 可以自动重建 build.zig/build.zig.zon。
	//
	// Explicit -gen replaces the recorded list; otherwise reuse the list so
	// later fetch runs regenerate the same packages automatically.
	gens := opt.Generate
	if len(gens) == 0 {
		gens = st.Generate
	}

	// 分区处理：
	//   - dir 已存在：项目内源码，立即生成；
	//   - dir 为空或不存在：先按名字匹配依赖，下载/解包后再生成。
	//
	// Partition: existing directories are generated immediately; empty or
	// missing directories are generated after the named dependency is localized.
	genByName := map[string]GenSpec{}
	upfront := map[string]bool{}
	genSeen := map[string]bool{}
	for i := range gens {
		if gens[i].Version == "" {
			gens[i].Version = "0.0.0"
		}
		gens[i].Dir = genDirForState(opt.Root, gens[i].Dir)
		if gens[i].Dir != "" {
			abs := filepath.Join(opt.Root, filepath.FromSlash(gens[i].Dir))
			if st, statErr := os.Stat(abs); statErr == nil && st.IsDir() {
				if _, err := GeneratePackage(gens[i], opt.Root, opt.Logger, opt.DryRun); err != nil {
					return err
				}
				upfront[gens[i].Name] = true
				genSeen[gens[i].Name] = true
				continue
			}
		}
		genByName[gens[i].Name] = gens[i]
	}

	client, err := newHTTPClient(opt.Proxy, opt.Timeout)
	if err != nil {
		return err
	}

	// 同一个来源（名称 + URL）在所有清单中必须落到同一个目录，否则 Zig 会
	// 把同一包的两份副本视为 hash 冲突。
	//
	// The same origin (name + URL) must resolve to one directory across all
	// manifests; otherwise Zig reports contradictory hashes.
	originDirs := map[string]string{}
	for _, rel := range st.ManifestNames() {
		ms := st.Manifests[rel]
		if ms == nil {
			continue
		}
		for name, sd := range ms.Dependencies {
			if sd == nil || sd.OriginalURL == "" || sd.PathFromRoot == "" {
				continue
			}
			key := originKey(name, sd.OriginalURL)
			if _, ok := originDirs[key]; ok {
				continue
			}
			originDirs[key] = filepath.Join(opt.Root, filepath.FromSlash(sd.PathFromRoot))
		}
	}

	e := &engine{
		opt:        opt,
		st:         st,
		client:     client,
		visited:    map[string]bool{},
		queue:      []string{opt.ZonPath()},
		canonical:  map[string]string{},
		destUsed:   map[string]bool{},
		genByName:  genByName,
		genFinal:   map[string]GenSpec{},
		genSeen:    genSeen,
		originDirs: originDirs,
	}
	if err := e.run(ctx); err != nil {
		return err
	}

	final := make([]GenSpec, 0, len(gens))
	var missing []string
	for _, g := range gens {
		if res, ok := e.genFinal[g.Name]; ok {
			final = append(final, res)
			continue
		}
		if upfront[g.Name] {
			final = append(final, g)
			continue
		}
		missing = append(missing, g.Name)
	}
	if len(missing) > 0 {
		if opt.DryRun {
			opt.Logger.Printf("[dry-run] gen: %s would be generated after the dependency is downloaded", strings.Join(missing, ", "))
		} else {
			return fmt.Errorf("gen: no localized dependency found for %s; run `zigdeps reset` (using the state file) and retry, or restore its .url manually", strings.Join(missing, ", "))
		}
	}
	if len(final) > 0 {
		st.Generate = final
	} else {
		st.Generate = nil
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

// originKey 唯一标识一个依赖来源（名字 + 原始地址）。
// originKey identifies a dependency origin (name + original URL).
func originKey(name, origin string) string {
	return name + "\x00" + origin
}

// originShort 返回来源地址的短哈希，用于生成不冲突的目录后缀。
// originShort returns a short hash of the origin for collision-free suffixes.
func originShort(origin string) string {
	sum := sha1.Sum([]byte(origin))
	return fmt.Sprintf("%x", sum[:6])
}

// canonicalDest 返回依赖在项目根 deps/ 下的规范目录。
//
// 同一来源永远映射到同一个目录；不同来源即使依赖名相同也会加哈希后缀，
// 避免 Zig 因“同名同版本不同路径”报 contradictory hash。
//
// canonicalDest returns the canonical directory under the project-level deps/.
// One origin always maps to one directory; name collisions get a hash suffix.
func (e *engine) canonicalDest(name, origin string, allowReuse bool) string {
	key := originKey(name, origin)
	if p, ok := e.canonical[key]; ok {
		return p
	}
	if p, ok := e.originDirs[key]; ok {
		e.canonical[key] = p
		e.destUsed[p] = true
		return p
	}

	depsRoot := filepath.Join(e.opt.Root, filepath.FromSlash(e.opt.DepsDir))
	candidate := filepath.Join(depsRoot, name)
	relCandidate := filepath.ToSlash(filepath.Join(e.opt.DepsDir, name))

	// 只有根清单可以复用上次运行留下的目录；嵌套清单里的同名依赖往往
	// 是完全不同的包（例如包装包与上游源码），不能复用。
	//
	// Only the root manifest may reuse previous directories; nested deps with the
	// same name are often different packages (wrapper vs upstream source).
	reusable := false
	if allowReuse && dirNonEmpty(candidate) {
		if ms := e.st.Manifests[filepath.ToSlash(e.opt.ZonName)]; ms != nil {
			if sd := ms.Dependencies[name]; sd != nil && sd.LocalPath == relCandidate {
				reusable = true
			}
		}
	}

	if !reusable && (e.destUsed[candidate] || dirNonEmpty(candidate)) {
		candidate = filepath.Join(depsRoot, name+"-"+originShort(origin))
	}

	e.canonical[key] = candidate
	e.destUsed[candidate] = true
	return candidate
}

// depRel 计算从清单目录到依赖目录的相对路径（正斜杠）。
// depRel computes the dependency path relative to a manifest directory.
func depRel(manifestDir, dest string) string {
	rel, err := filepath.Rel(manifestDir, dest)
	if err != nil {
		return filepath.ToSlash(dest)
	}
	return filepath.ToSlash(rel)
}

// maybeGenerate 在依赖目录就绪后，按依赖名生成 build.zig/build.zig.zon。
//
// maybeGenerate generates a Zig package for a localized dependency when a
// matching name-based -gen spec was requested.
func (e *engine) maybeGenerate(depName, dir string) error {
	spec, ok := e.genByName[depName]
	if !ok || e.genSeen[depName] {
		return nil
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return nil
	}
	spec.Dir = genDirForState(e.opt.Root, dir)
	if _, err := GeneratePackage(spec, e.opt.Root, e.opt.Logger, e.opt.DryRun); err != nil {
		return err
	}
	e.genSeen[depName] = true
	e.genFinal[depName] = spec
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
	isRootManifest := relManifest == filepath.ToSlash(e.opt.ZonName)

	for _, f := range depsStruct.Fields {
		info, err := inspectDep(doc, f)
		if err != nil {
			return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
		}

		// 已经是本地 path 依赖：若目标缺失则按状态里的原始地址恢复；
		// 若目标里还有清单，继续递归处理。
		//
		// Already a path dependency: recover a missing target from the original
		// URL recorded in the state, then recurse if it has its own manifest.
		if info.Path != "" {
			target := filepath.Join(manifestDir, filepath.FromSlash(info.Path))
			inside := withinRoot(e.opt.Root, target)
			if !inside {
				e.opt.Logger.Printf("skip manifest outside project root: %s", target)
				e.skipped++
				continue
			}

			sd := ms.Dependencies[f.Name]
			missing := !dirNonEmpty(target)
			if sd != nil && (e.opt.Force || missing) {
				if missing {
					e.opt.Logger.Printf("restore missing dependency %s -> %s", f.Name, relSlash(e.opt.Root, target))
				}
				force := e.opt.Force || missing
				switch sd.Kind {
				case "git":
					if repo, ref, err := parseGitURL(sd.OriginalURL); err == nil {
						if e.opt.DryRun {
							e.opt.Logger.Printf("[dry-run] would re-clone %s -> %s", repo, sd.PathFromRoot)
						} else {
							cloneOpt := e.opt
							cloneOpt.Force = force
							if err := cloneGit(ctx, repo, ref, target, cloneOpt); err != nil {
								return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
							}
						}
					}
				case "archive":
					if isHTTPURL(sd.OriginalURL) {
						ext := archiveExt(sd.OriginalURL)
						archivePath := target + ext
						if e.opt.DryRun {
							e.opt.Logger.Printf("[dry-run] would re-download %s -> %s", sd.OriginalURL, relSlash(e.opt.Root, archivePath))
						} else {
							if err := downloadFile(ctx, e.client, sd.OriginalURL, archivePath, true, e.opt.Logger, relSlash(e.opt.Root, archivePath)); err != nil {
								return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
							}
							if err := extractArchive(archivePath, target, force, e.opt.Logger, sd.PathFromRoot); err != nil {
								return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
							}
						}
					}
				}
			}

			if !e.opt.DryRun && dirNonEmpty(target) {
				patchLegacyZigApis(target, e.opt.Logger)
			}
			if err := e.maybeGenerate(f.Name, target); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}

			if dirHasManifest(target) {
				e.queue = append(e.queue, filepath.Join(target, "build.zig.zon"))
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

			dest := e.canonicalDest(f.Name, info.URL, isRootManifest)
			localRel := depRel(manifestDir, dest)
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
			patchLegacyZigApis(dest, e.opt.Logger)
			if err := e.maybeGenerate(f.Name, dest); err != nil {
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
			// 归档依赖：下载后解包成 deps/<name>，改写为 .path。
			// 不能只改写成本地 tar.gz 路径，因为下级清单里的 .url 必须是
			// 合法 URI（相对路径会报 invalid URI）。
			//
			// Archive deps are downloaded, extracted to deps/<name> and rewritten
			// to .path; relative .url values are invalid in transitive manifests.
			ext := archiveExt(info.URL)
			dest := e.canonicalDest(f.Name, info.URL, isRootManifest)
			archivePath := dest + ext
			localRel := depRel(manifestDir, dest)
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
			if err := downloadFile(ctx, e.client, info.URL, archivePath, e.opt.Force, e.opt.Logger, relSlash(e.opt.Root, archivePath)); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}
			if err := extractArchive(archivePath, dest, e.opt.Force, e.opt.Logger, sd.PathFromRoot); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}
			patchLegacyZigApis(dest, e.opt.Logger)
			if err := e.maybeGenerate(f.Name, dest); err != nil {
				return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
			}
			if info.HashField == nil {
				return fmt.Errorf("%s: dependency %q has no hash field", relManifest, f.Name)
			}
			edits = append(edits, doc.EditReplaceName(*info.URLField, "path"))
			valueEdit, err := doc.EditReplaceString(*info.URLField, localRel)
			if err != nil {
				return err
			}
			edits = append(edits, valueEdit)
			edits = append(edits, doc.EditRemoveField(string(data), *info.HashField))
			if dirHasManifest(dest) {
				e.queue = append(e.queue, filepath.Join(dest, "build.zig.zon"))
			}

		default:
			// 本地归档（如 deps/openh264.tar.gz）：同样解包成 deps/<name>，
			// 改写为 .path，保证下级清单不会出现非法相对 URL。
			//
			// A local archive path such as deps/openh264.tar.gz is extracted the
			// same way so transitive manifests never contain a relative .url.
			if info.URL != "" && !filepath.IsAbs(info.URL) && archiveKind(info.URL) != "" {
				archivePath := filepath.Join(manifestDir, filepath.FromSlash(info.URL))
				st, statErr := os.Stat(archivePath)
				if statErr == nil && !st.IsDir() && withinRoot(e.opt.Root, archivePath) {
					dest := e.canonicalDest(f.Name, "file:"+filepath.ToSlash(archivePath), isRootManifest)
					localRel := depRel(manifestDir, dest)

					if e.opt.DryRun {
						e.opt.Logger.Printf("[dry-run] %s: local archive -> %s", f.Name, relSlash(e.opt.Root, dest))
						e.fetched++
						continue
					}

					// 若上一次本地化已记录远程原始地址，-force 时先重新下载。
					// With -force, refresh the archive from the recorded remote URL.
					sd := ms.Dependencies[f.Name]
					if sd != nil && sd.Kind == "archive" && e.opt.Force && isHTTPURL(sd.OriginalURL) {
						if err := downloadFile(ctx, e.client, sd.OriginalURL, archivePath, true, e.opt.Logger, relSlash(e.opt.Root, archivePath)); err != nil {
							return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
						}
					}
					if err := extractArchive(archivePath, dest, e.opt.Force, e.opt.Logger, relSlash(e.opt.Root, dest)); err != nil {
						return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
					}
					patchLegacyZigApis(dest, e.opt.Logger)
					if err := e.maybeGenerate(f.Name, dest); err != nil {
						return fmt.Errorf("%s: dependency %q: %w", relManifest, f.Name, err)
					}

					// 已有状态时保留最早的原始条目，避免 restore 退化成再次
					// 指向本地文件。
					// Keep the earliest original entry so restore stays useful.
					if sd == nil || sd.OriginalEntry == "" {
						sd = &StateDep{
							Kind:          "archive",
							OriginalURL:   info.URL,
							OriginalHash:  info.Hash,
							OriginalEntry: info.Raw,
							Lazy:          info.Lazy,
						}
					}
					sd.LocalPath = localRel
					sd.PathFromRoot = relSlash(e.opt.Root, dest)
					ms.Dependencies[f.Name] = sd

					if info.URLField == nil {
						return fmt.Errorf("%s: dependency %q has no url field", relManifest, f.Name)
					}
					edits = append(edits, doc.EditReplaceName(*info.URLField, "path"))
					valueEdit, err := doc.EditReplaceString(*info.URLField, localRel)
					if err != nil {
						return err
					}
					edits = append(edits, valueEdit)
					if info.HashField != nil {
						edits = append(edits, doc.EditRemoveField(string(data), *info.HashField))
					}
					if dirHasManifest(dest) {
						e.queue = append(e.queue, filepath.Join(dest, "build.zig.zon"))
					}
					e.fetched++
					continue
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

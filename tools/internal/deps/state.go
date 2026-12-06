package deps

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// State 是写入 build.zig.zon.json 的顶层结构。
//
// State is the document stored in build.zig.zon.json. It records, for every
// manifest that was rewritten, the original dependency fields so that the
// rewrite is auditable and can be reverted with `ffdeps restore`.
type State struct {
	// Version 是状态文件格式版本。
	// Version is the state file format version.
	Version int `json:"version"`

	// GeneratedAt 是 UTC RFC3339 时间戳。
	// GeneratedAt is the UTC RFC3339 timestamp of the last run.
	GeneratedAt string `json:"generated_at"`

	// ProjectRoot 是项目根相对当前工作目录的路径，只记录相对目录。
	// ProjectRoot is the project root relative to the working directory.
	ProjectRoot string `json:"project_root"`

	// Scripts 保存可由 `zigdeps build` 执行的命令脚本。
	// Scripts holds command scripts executed by `zigdeps build`.
	Scripts map[string]Script `json:"scripts,omitempty"`

	// Generate 记录需要自动生成 build.zig/build.zig.zon 的 C/C++ 依赖参数。
	// Generate records dependencies whose Zig package is generated from sources.
	Generate []GenSpec `json:"generate,omitempty"`

	// Dependencies 是根清单的依赖镜像，方便直接查看。
	// Dependencies mirrors the root manifest for convenience.
	Dependencies map[string]*StateDep `json:"dependencies,omitempty"`

	// Manifests 以相对路径为键，记录每个被处理清单的依赖。
	// Manifests is keyed by manifest path relative to the project root.
	Manifests map[string]*ManifestState `json:"manifests"`
}

// ManifestState 是单个 build.zig.zon 的处理记录。
// ManifestState is the record for one build.zig.zon.
type ManifestState struct {
	Dependencies map[string]*StateDep `json:"dependencies"`
}

// StateDep 记录一个依赖的原始值与本地化结果。
// StateDep records the original value and the localized result of one dependency.
type StateDep struct {
	// Kind 为 "git" 或 "archive"。
	// Kind is either "git" or "archive".
	Kind string `json:"kind"`

	// OriginalURL 是原始 url 字段的完整值（git+https://... 或 https://...）。
	// OriginalURL is the original `url` value.
	OriginalURL string `json:"original_url"`

	// OriginalHash 是原始 hash 字段（如果有）。
	// OriginalHash is the original `hash` value, if any.
	OriginalHash string `json:"original_hash,omitempty"`

	// OriginalEntry 是原始依赖结构体的完整源码文本，用于无损恢复。
	// OriginalEntry is the exact source text of the original dependency struct.
	OriginalEntry string `json:"original_entry"`

	// LocalPath 是写回清单的路径，相对于该清单所在目录。
	// LocalPath is the value written into the manifest, relative to that manifest.
	LocalPath string `json:"local_path"`

	// PathFromRoot 是本地路径相对项目根的位置，便于人工排查。
	// PathFromRoot is the local path relative to the project root.
	PathFromRoot string `json:"path_from_root,omitempty"`

	// Repo 与 Ref 是 git 依赖解析出的仓库地址和引用。
	// Repo and Ref are the parsed git repository URL and reference.
	Repo string `json:"repo,omitempty"`
	Ref  string `json:"ref,omitempty"`

	// Lazy 保留原始清单中的 lazy 标记。
	// Lazy preserves the original `lazy` flag.
	Lazy bool `json:"lazy,omitempty"`
}

// LoadState 读取状态文件；文件不存在时返回一个空状态。
// LoadState reads the state file, returning an empty state when it is missing.
func LoadState(path string) (*State, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{Version: 1, Manifests: map[string]*ManifestState{}}, nil
		}
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if st.Manifests == nil {
		st.Manifests = map[string]*ManifestState{}
	}
	return &st, nil
}

// StateExists 判断状态文件是否存在。
// StateExists reports whether the state file exists.
func StateExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// SaveState 原子地写入状态文件。
// SaveState writes the state file atomically.
func SaveState(path string, st *State) error {
	st.Version = 1
	if st.Manifests == nil {
		st.Manifests = map[string]*ManifestState{}
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return writeFileAtomic(path, b)
}

// Manifest 返回指定清单的记录，不存在时创建。
// Manifest returns the record for a manifest, creating it if needed.
func (s *State) Manifest(rel string) *ManifestState {
	if s.Manifests == nil {
		s.Manifests = map[string]*ManifestState{}
	}
	ms := s.Manifests[rel]
	if ms == nil {
		ms = &ManifestState{Dependencies: map[string]*StateDep{}}
		s.Manifests[rel] = ms
	}
	if ms.Dependencies == nil {
		ms.Dependencies = map[string]*StateDep{}
	}
	return ms
}

// Finalize 把根清单的依赖同步到顶层 Dependencies 字段。
// Finalize mirrors the root manifest entries into the top-level field.
func (s *State) Finalize(rootManifest string) {
	if ms := s.Manifests[rootManifest]; ms != nil {
		s.Dependencies = ms.Dependencies
	}
}

// ManifestNames 返回排序后的清单相对路径。
// ManifestNames returns manifest paths in sorted order.
func (s *State) ManifestNames() []string {
	names := make([]string, 0, len(s.Manifests))
	for name := range s.Manifests {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

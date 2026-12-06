// Package zon 提供 build.zig.zon 的最小化词法分析、结构解析与无损改写能力。
//
// Package zon provides a minimal tokenizer, structural parser and lossless
// rewriter for build.zig.zon. It intentionally does not evaluate values: the
// dependency tool only needs field locations and source spans, so that the
// manifest can be patched while keeping comments and formatting untouched.
package zon

import (
	"fmt"
	"sort"
	"strings"
)

// TokenKind 表示一个词法单元的类型。
// TokenKind is the kind of a lexical token.
type TokenKind int

const (
	TokEOF      TokenKind = iota
	TokLBrace             // {
	TokRBrace             // }
	TokLBracket           // [
	TokRBracket           // ]
	TokLParen             // (
	TokRParen             // )
	TokDot                // .
	TokComma              // ,
	TokEqual              // =
	TokString             // "..."
	TokIdent              // identifier, e.g. dependencies / true / false
	TokAtom               // numbers and other literals
)

// Token 保存词法单元及其在源文件中的字节区间 [Start, End)。
// Token is a lexical unit plus its byte span [Start, End) in the source.
type Token struct {
	Kind  TokenKind
	Text  string
	Start int
	End   int
}

// Field 描述结构体中的一个字段 `.name = value`。
// DotTok 指向字段名前的 `.`，便于整行删除字段。
//
// Field describes one `.name = value` entry of a struct literal. DotTok points
// at the leading dot so a field can be removed including its punctuation.
type Field struct {
	Name       string
	DotTok     int
	NameTok    int
	ValueStart int // 值起始 token 下标 / first token index of the value
	ValueEnd   int // 值结束 token 下标（不含）/ one past the last token index
}

// Document 是 build.zig.zon 顶层结构体及其 token 流。
// Document is the top-level struct literal of build.zig.zon plus its tokens.
type Document struct {
	Src      string
	Tokens   []Token
	OpenTok  int
	Fields   []Field
	CloseTok int
}

// Struct 表示一个 `.{ ... }` 结构体字面量。
// Struct represents a `.{ ... }` struct literal.
type Struct struct {
	OpenTok  int
	CloseTok int
	Fields   []Field
	Doc      *Document
}

// Edit 表示对源文件的一次替换操作。
// Edit is one replacement to apply to the source text.
type Edit struct {
	Start       int
	End         int
	Replacement string
}

// Tokenize 把 ZON 源码切分为 token；会跳过空白、行注释与（可嵌套的）块注释。
//
// Tokenize splits ZON source into tokens, skipping whitespace, line comments and
// (nested) block comments. It only understands the subset of Zig/ZON syntax
// that appears in build.zig.zon files.
func Tokenize(src string) ([]Token, error) {
	toks := make([]Token, 0, 256)
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case isSpace(c):
			i++

		// 行注释 / line comment
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}

		// 块注释，支持嵌套 / block comment, nesting supported
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			start := i
			i += 2
			depth := 1
			for i < len(src) && depth > 0 {
				if i+1 < len(src) && src[i] == '/' && src[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if i+1 < len(src) && src[i] == '*' && src[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth != 0 {
				return nil, fmt.Errorf("unterminated block comment starting at byte %d", start)
			}

		// 双引号字符串 / double-quoted string
		case c == '"':
			start := i
			i++
			closed := false
			for i < len(src) {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == '"' {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string starting at byte %d", start)
			}
			toks = append(toks, Token{Kind: TokString, Text: src[start:i], Start: start, End: i})

		case c == '{':
			toks = append(toks, Token{Kind: TokLBrace, Text: "{", Start: i, End: i + 1})
			i++
		case c == '}':
			toks = append(toks, Token{Kind: TokRBrace, Text: "}", Start: i, End: i + 1})
			i++
		case c == '[':
			toks = append(toks, Token{Kind: TokLBracket, Text: "[", Start: i, End: i + 1})
			i++
		case c == ']':
			toks = append(toks, Token{Kind: TokRBracket, Text: "]", Start: i, End: i + 1})
			i++
		case c == '(':
			toks = append(toks, Token{Kind: TokLParen, Text: "(", Start: i, End: i + 1})
			i++
		case c == ')':
			toks = append(toks, Token{Kind: TokRParen, Text: ")", Start: i, End: i + 1})
			i++
		case c == '.':
			toks = append(toks, Token{Kind: TokDot, Text: ".", Start: i, End: i + 1})
			i++
		case c == ',':
			toks = append(toks, Token{Kind: TokComma, Text: ",", Start: i, End: i + 1})
			i++
		case c == '=':
			toks = append(toks, Token{Kind: TokEqual, Text: "=", Start: i, End: i + 1})
			i++

		// 标识符 / identifier
		case isIdentStart(c):
			start := i
			i++
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			toks = append(toks, Token{Kind: TokIdent, Text: src[start:i], Start: start, End: i})

		// 数字（含十六进制/浮点）/ numbers (hex and float included)
		case isDigit(c) || (c == '-' && i+1 < len(src) && isDigit(src[i+1])):
			start := i
			if src[i] == '-' {
				i++
			}
			for i < len(src) {
				ch := src[i]
				if isDigit(ch) || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') ||
					ch == 'x' || ch == 'X' || ch == '_' || ch == '.' {
					i++
					continue
				}
				// 科学计数法指数符号 / sign after exponent
				if (ch == '+' || ch == '-') && i > start && (src[i-1] == 'e' || src[i-1] == 'E') {
					i++
					continue
				}
				break
			}
			toks = append(toks, Token{Kind: TokAtom, Text: src[start:i], Start: start, End: i})

		// 其它原子（如 `?`、`*` 等）/ any other atom
		default:
			start := i
			for i < len(src) {
				ch := src[i]
				if isSpace(ch) || strings.ContainsRune("{}[](),=.", rune(ch)) {
					break
				}
				i++
			}
			if i == start {
				i++
			}
			toks = append(toks, Token{Kind: TokAtom, Text: src[start:i], Start: start, End: i})
		}
	}
	toks = append(toks, Token{Kind: TokEOF, Text: "", Start: len(src), End: len(src)})
	return toks, nil
}

// Parse 解析顶层 `.{ ... }` 结构体。
// Parse parses the top-level `.{ ... }` struct literal.
func Parse(src string) (*Document, error) {
	toks, err := Tokenize(src)
	if err != nil {
		return nil, err
	}
	i := 0
	if toks[i].Kind == TokDot {
		i++
	}
	if toks[i].Kind != TokLBrace {
		return nil, fmt.Errorf("expected top-level struct at byte %d", toks[i].Start)
	}
	fields, close, err := parseStruct(toks, i)
	if err != nil {
		return nil, err
	}
	return &Document{
		Src:      src,
		Tokens:   toks,
		OpenTok:  i,
		Fields:   fields,
		CloseTok: close,
	}, nil
}

// parseStruct 从 `{` token 开始解析字段列表，返回字段和 `}` 的下标。
// parseStruct parses a struct starting at the `{` token and returns the fields
// plus the index of the closing `}`.
func parseStruct(toks []Token, open int) ([]Field, int, error) {
	if open >= len(toks) || toks[open].Kind != TokLBrace {
		return nil, 0, fmt.Errorf("expected '{' at byte %d", toks[open].Start)
	}
	fields := make([]Field, 0, 16)
	i := open + 1
	for {
		if i >= len(toks) {
			return nil, 0, fmt.Errorf("unexpected end of file inside struct")
		}
		if toks[i].Kind == TokRBrace {
			return fields, i, nil
		}
		if toks[i].Kind != TokDot {
			return nil, 0, fmt.Errorf("expected field name starting with '.' at byte %d", toks[i].Start)
		}
		dot := i
		i++
		if i >= len(toks) || toks[i].Kind != TokIdent {
			return nil, 0, fmt.Errorf("expected identifier after '.' at byte %d", toks[dot].Start)
		}
		nameTok := i
		name := toks[i].Text
		i++
		if i >= len(toks) || toks[i].Kind != TokEqual {
			return nil, 0, fmt.Errorf("expected '=' after field %q at byte %d", name, toks[i].Start)
		}
		i++
		valueStart := i
		valueEnd := SkipValue(toks, i)
		if valueEnd <= valueStart {
			return nil, 0, fmt.Errorf("empty value for field %q at byte %d", name, toks[valueStart].Start)
		}
		fields = append(fields, Field{
			Name:       name,
			DotTok:     dot,
			NameTok:    nameTok,
			ValueStart: valueStart,
			ValueEnd:   valueEnd,
		})
		i = valueEnd
		if i < len(toks) && toks[i].Kind == TokComma {
			i++
			continue
		}
		if i < len(toks) && toks[i].Kind == TokRBrace {
			return fields, i, nil
		}
		return nil, 0, fmt.Errorf("expected ',' or '}' after field %q at byte %d", name, toks[i].Start)
	}
}

// SkipValue 返回跳过当前值之后的下一个 token 下标。
// SkipValue returns the token index just past the value starting at i.
func SkipValue(toks []Token, i int) int {
	if i >= len(toks) {
		return i
	}
	switch toks[i].Kind {
	case TokDot:
		// `.{ ... }` 或 `.EnumLiteral` / struct literal or enum literal
		if i+1 < len(toks) && toks[i+1].Kind == TokLBrace {
			return skipBalanced(toks, i+1)
		}
		return i + 2
	case TokLBrace, TokLBracket, TokLParen:
		return skipBalanced(toks, i)
	default:
		return i + 1
	}
}

// skipBalanced 在同类型括号上做配对跳过。
// skipBalanced skips a balanced pair of the same bracket kind.
func skipBalanced(toks []Token, open int) int {
	var closeKind TokenKind
	switch toks[open].Kind {
	case TokLBrace:
		closeKind = TokRBrace
	case TokLBracket:
		closeKind = TokRBracket
	case TokLParen:
		closeKind = TokRParen
	default:
		return open + 1
	}
	depth := 0
	for i := open; i < len(toks); i++ {
		if toks[i].Kind == toks[open].Kind {
			depth++
		} else if toks[i].Kind == closeKind {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(toks) - 1
}

// Field 按名字查找顶层字段。
// Field looks up a top-level field by name.
func (d *Document) Field(name string) *Field {
	for i := range d.Fields {
		if d.Fields[i].Name == name {
			return &d.Fields[i]
		}
	}
	return nil
}

// StructAt 把某个字段的值解析为结构体。
// StructAt parses the value of a field as a struct literal.
func (d *Document) StructAt(valueStart int) (*Struct, error) {
	i := valueStart
	if i < len(d.Tokens) && d.Tokens[i].Kind == TokDot {
		i++
	}
	if i >= len(d.Tokens) || d.Tokens[i].Kind != TokLBrace {
		return nil, fmt.Errorf("expected struct literal at byte %d", d.Tokens[valueStart].Start)
	}
	fields, close, err := parseStruct(d.Tokens, i)
	if err != nil {
		return nil, err
	}
	return &Struct{OpenTok: i, CloseTok: close, Fields: fields, Doc: d}, nil
}

// Field 按名字查找结构体字段。
// Field looks up a struct field by name.
func (s *Struct) Field(name string) *Field {
	for i := range s.Fields {
		if s.Fields[i].Name == name {
			return &s.Fields[i]
		}
	}
	return nil
}

// RawValue 返回字段值的原始源文本。
// RawValue returns the exact source text of a field value.
func (d *Document) RawValue(f Field) string {
	start, end := d.ValueSpan(f)
	return d.Src[start:end]
}

// ValueSpan 返回字段值在源文件中的字节区间。
// ValueSpan returns the byte span of a field value in the source.
func (d *Document) ValueSpan(f Field) (int, int) {
	return d.Tokens[f.ValueStart].Start, d.Tokens[f.ValueEnd-1].End
}

// EditReplaceName 生成“替换字段名”的编辑。
// EditReplaceName builds an edit replacing a field name.
func (d *Document) EditReplaceName(f Field, name string) Edit {
	t := d.Tokens[f.NameTok]
	return Edit{Start: t.Start, End: t.End, Replacement: name}
}

// EditReplaceString 生成“替换字符串字面量”的编辑。
// EditReplaceString builds an edit replacing a string literal value.
func (d *Document) EditReplaceString(f Field, value string) (Edit, error) {
	t := d.Tokens[f.ValueStart]
	if t.Kind != TokString {
		return Edit{}, fmt.Errorf("field %q is not a string literal at byte %d", f.Name, t.Start)
	}
	return Edit{Start: t.Start, End: t.End, Replacement: Quote(value)}, nil
}

// EditRemoveField 生成“删除字段”的编辑。
// 若该字段独占一行，会连同整行一起删除，保持文件整洁。
//
// EditRemoveField builds an edit removing a field. When the field occupies its
// own line, the whole line is removed to keep the file tidy.
func (d *Document) EditRemoveField(src string, f Field) Edit {
	start := d.Tokens[f.DotTok].Start
	end := d.Tokens[f.ValueEnd-1].End

	// 连同尾随逗号一起删除 / include trailing comma
	if f.ValueEnd < len(d.Tokens) && d.Tokens[f.ValueEnd].Kind == TokComma {
		end = d.Tokens[f.ValueEnd].End
	}

	// 如果字段前面只有缩进、后面只有空白+换行，则删除整行。
	// If the field is alone on its line, expand the edit to the whole line.
	lineStart := start
	for lineStart > 0 && (src[lineStart-1] == ' ' || src[lineStart-1] == '\t') {
		lineStart--
	}
	if lineStart > 0 && src[lineStart-1] == '\n' {
		lineEnd := end
		for lineEnd < len(src) && (src[lineEnd] == ' ' || src[lineEnd] == '\t') {
			lineEnd++
		}
		if lineEnd < len(src) && src[lineEnd] == '\r' {
			lineEnd++
		}
		if lineEnd < len(src) && src[lineEnd] == '\n' {
			lineEnd++
		}
		start, end = lineStart, lineEnd
	}
	return Edit{Start: start, End: end}
}

// ApplyEdits 按偏移量应用编辑；编辑区间不允许重叠。
// ApplyEdits applies edits by offset. Overlapping edits are rejected.
func ApplyEdits(src string, edits []Edit) (string, error) {
	if len(edits) == 0 {
		return src, nil
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].Start < edits[j].Start })
	var b strings.Builder
	last := 0
	for _, e := range edits {
		if e.Start < last || e.End < e.Start || e.End > len(src) {
			return "", fmt.Errorf("invalid or overlapping edit [%d,%d)", e.Start, e.End)
		}
		b.WriteString(src[last:e.Start])
		b.WriteString(e.Replacement)
		last = e.End
	}
	b.WriteString(src[last:])
	return b.String(), nil
}

// Unquote 解析 ZON 字符串字面量（支持常见转义）。
// Unquote decodes a ZON string literal with the common escape sequences.
func Unquote(raw string) (string, error) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return "", fmt.Errorf("not a string literal: %q", raw)
	}
	var b strings.Builder
	for i := 1; i < len(raw)-1; i++ {
		c := raw[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(raw)-1 {
			return "", fmt.Errorf("bad escape at end of %q", raw)
		}
		switch raw[i] {
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		default:
			// 未知转义按原字符处理 / best effort for unknown escapes
			b.WriteByte(raw[i])
		}
	}
	return b.String(), nil
}

// Quote 把字符串编码为 ZON 双引号字面量。
// Quote encodes a string as a ZON double-quoted literal.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }
func isDigit(b byte) bool { return b >= '0' && b <= '9' }
func isIdentStart(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
func isIdentPart(b byte) bool { return isIdentStart(b) || isDigit(b) }

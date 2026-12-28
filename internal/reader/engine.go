// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：分页引擎对外接口、阅读位置映射、自动阅读计时与正文搜索。

// Package reader 提供与界面无关的分页、定位搜索和自动阅读计时。
package reader

import (
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Page 表示阅读条的一段内容；Start 包含起点，End 不包含终点，均为 UTF-8 字节偏移。
type Page struct {
	Start, End     int
	Text           string
	Characters     int  // 非空白扩展字素数量，用于自动阅读停留时间。
	ParagraphStart bool // 标记该页是否为自然段开头。
}

// Options 控制分页行为；零值保持紧凑多段拼页且不缩进。
type Options struct {
	ParagraphPaging bool
}

// Hit 保存正文匹配的原始字节位置、上下文摘要及按字节计算的百分比。
type Hit struct {
	Offset   int
	Snippet  string
	Progress float64
}

// Engine 持有规范化正文和当前排版生成的各段，不负责磁盘或 UI 状态。
type Engine struct {
	Text  string
	Pages []Page
}

// New 按每行视觉宽度和显示行数排版正文（紧凑拼页，不按自然段强制断页或缩进）。
func New(text string, width, lines int) *Engine {
	return NewWithOptions(text, width, lines, Options{})
}

// NewWithOptions 按每行视觉宽度、显示行数及分页选项排版正文；优先按 Unicode UAX #14 断行边界
// （英文整词）换行，超长不可断段再按扩展字素边界切分，避免拆开 emoji 或组合字符。
// 开启 ParagraphPaging 时每页只属于同一自然段，并为新段首行添加轻量缩进（不计入字节偏移和字数）。
func NewWithOptions(text string, width, lines int, opts Options) *Engine {
	e := &Engine{Text: text}
	width = max(10, min(80, width))
	lines = max(1, min(5, lines))
	maxUnits := width * fullWidthUnits

	appendGroup := func(rows []Page) {
		for i := 0; i < len(rows); i += lines {
			group := rows[i:min(i+lines, len(rows))]
			parts := make([]string, len(group))
			n := 0
			for j, row := range group {
				parts[j] = row.Text
				n += row.Characters
			}
			e.Pages = append(e.Pages, Page{
				Start:          group[0].Start,
				End:            group[len(group)-1].End,
				Text:           strings.Join(parts, "\n"),
				Characters:     n,
				ParagraphStart: group[0].ParagraphStart,
			})
		}
	}

	var compactRows []Page
	for _, span := range splitParagraphs(text) {
		para := text[span.start:span.end]
		indent := ""
		if opts.ParagraphPaging {
			indent = ParagraphIndent(para)
		}
		paraRows := wrapParagraph(para, span.start, maxUnits, indent)
		if len(paraRows) > 0 {
			paraRows[0].ParagraphStart = true
		}
		if opts.ParagraphPaging {
			appendGroup(paraRows)
		} else {
			compactRows = append(compactRows, paraRows...)
		}
	}
	if !opts.ParagraphPaging {
		appendGroup(compactRows)
	}

	if len(e.Pages) == 0 {
		e.Pages = []Page{{0, 0, "", 0, false}}
	}
	return e
}

// ParagraphIndent 根据自然段前若干个可见字素返回首行缩进前缀。
// 若出现中日韩/全角字符，或段落无字母但含全角歧义标点（如“……”），使用两个全角空格；否则使用四个半角空格。
func ParagraphIndent(text string) string {
	rest, state := text, -1
	hasLetter, hasAmbiguousWide := false, false
	seen := 0
	for len(rest) > 0 && seen < indentLookaheadClusters {
		cluster, next, boundaries, newState := uniseg.StepString(rest, state)
		rest, state = next, newState
		w := boundaries >> uniseg.ShiftWidth
		if w <= 0 || isSpaceOrFormatCluster(cluster) {
			continue
		}
		seen++
		r, _ := utf8.DecodeRuneInString(cluster)
		if isCJKOrFullWidth(r) {
			return cjkIndent
		}
		if unicode.IsLetter(r) {
			hasLetter = true
		}
		if isFullWidthAmbiguous(r) {
			hasAmbiguousWide = true
		}
	}
	if !hasLetter && hasAmbiguousWide {
		return cjkIndent
	}
	return latinIndent
}

type byteSpan struct {
	start, end int
}

// splitParagraphs 按 \r\n、\r、\n、\f、\v 及 Unicode 强制换行符（NEL/LS/PS）切分自然段，
// 返回每段在原文本中的字节范围，不丢弃字节偏移信息。
func splitParagraphs(text string) []byteSpan {
	var spans []byteSpan
	start := 0
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			if b == '\r' || b == '\n' || b == '\f' || b == '\v' {
				if i > start {
					spans = append(spans, byteSpan{start, i})
				}
				if b == '\r' && i+1 < len(text) && text[i+1] == '\n' {
					i++
				}
				i++
				start = i
				continue
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '\u0085' || r == '\u2028' || r == '\u2029' {
			if i > start {
				spans = append(spans, byteSpan{start, i})
			}
			i += size
			start = i
			continue
		}
		i += size
	}
	if len(text) > start {
		spans = append(spans, byteSpan{start, len(text)})
	}
	return spans
}

// FindPage 二分查找包含 offset 的段落；到达或超过末尾时返回最后一段。
// 若 offset 落在被 strip 掉的段间换行符或纯空白段字节上，自动向前吸附到下一段首页。
func (e *Engine) FindPage(offset int) int {
	if len(e.Pages) == 0 {
		return 0
	}
	i := sort.Search(len(e.Pages), func(i int) bool { return e.Pages[i].End > offset })
	return min(i, len(e.Pages)-1)
}

// Delay 按非空白字素数和每秒阅读速度计算停留时长，最短为 350 毫秒。
func (p Page) Delay(speed int) time.Duration {
	speed = max(1, min(30, speed))
	return max(350*time.Millisecond, time.Duration(max(1, p.Characters))*time.Second/time.Duration(speed))
}

// Search 执行忽略 Unicode 大小写的子串搜索，最多返回 200 个不重叠匹配。
// 结果位置始终指向原始正文，摘要只在 Unicode 码点边界截取。
func (e *Engine) Search(query string, limit int) []Hit {
	query = strings.TrimSpace(query)
	if query == "" || limit < 1 {
		return nil
	}
	limit = min(limit, 200)
	// 转小写可能改变 UTF-8 长度；只记录偏移差发生变化的位置，避免每字节分配一个整数。
	var folded strings.Builder
	type shift struct{ at, delta int }
	shifts := []shift{{0, 0}}
	for offset, r := range e.Text {
		s := string(unicode.ToLower(r))
		folded.WriteString(s)
		delta := offset + utf8.RuneLen(r) - folded.Len()
		if delta != shifts[len(shifts)-1].delta {
			shifts = append(shifts, shift{folded.Len(), delta})
		}
	}
	originalOffset := func(at int) int {
		i := sort.Search(len(shifts), func(i int) bool { return shifts[i].at > at }) - 1
		return at + shifts[max(0, i)].delta
	}
	haystack := folded.String()
	needle := strings.Map(unicode.ToLower, query)
	var hits []Hit
	for from := 0; from < len(haystack) && len(hits) < limit; {
		index := strings.Index(haystack[from:], needle)
		if index < 0 {
			break
		}
		index += from
		offset := originalOffset(index)
		to := originalOffset(index + len(needle))
		left := offset
		for n := 0; n < 22 && left > 0; n++ {
			_, size := utf8.DecodeLastRuneInString(e.Text[:left])
			left -= size
		}
		right := to
		for n := 0; n < 38 && right < len(e.Text); n++ {
			_, size := utf8.DecodeRuneInString(e.Text[right:])
			right += size
		}
		snippet := strings.ReplaceAll(e.Text[left:right], "\n", " ")
		if left > 0 {
			snippet = "…" + snippet
		}
		if right < len(e.Text) {
			snippet += "…"
		}
		hits = append(hits, Hit{offset, snippet, float64(offset) * 100 / float64(max(1, len(e.Text)))})
		from = index + len(needle)
	}
	return hits
}

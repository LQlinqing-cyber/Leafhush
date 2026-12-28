// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：基于 Unicode UAX #14 词边界与不可拆原子字素簇的单段折行器。

package reader

import (
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

// atomicCluster 表示排版时不可跨行拆分的最小字素单元；
// 当空白或零宽格式簇后紧跟组合附加符号（如 "\u200b\u0301"、"\u200b\u093e"）时合并为同一单元。
type atomicCluster struct {
	text         string
	units        int
	visible      int
	lineBoundary int
	ignorable    bool
}

func nextAtomicCluster(s string, state int) (atom atomicCluster, rest string, newState int) {
	cluster, next, boundaries, st := uniseg.StepString(s, state)
	w := boundaries >> uniseg.ShiftWidth
	u := graphemeUnits(cluster, w)
	lineBoundary := boundaries & uniseg.MaskLine

	if isSpaceOrFormatCluster(cluster) {
		if !hasLeadingCombiningMark(next) {
			return atomicCluster{
				text:         cluster,
				units:        u,
				lineBoundary: lineBoundary,
				ignorable:    true,
			}, next, st
		}
		endLen := len(cluster)
		vis := 0
		if w > 0 {
			vis = 1
		}
		for hasLeadingCombiningMark(next) {
			var mark string
			mark, next, boundaries, st = uniseg.StepString(next, st)
			endLen += len(mark)
			mw := boundaries >> uniseg.ShiftWidth
			u += graphemeUnits(mark, mw)
			if mw > 0 {
				vis = 1
			}
			lineBoundary = boundaries & uniseg.MaskLine
		}
		return atomicCluster{
			text:         s[:endLen],
			units:        max(u, nonASCIILowerUnits),
			visible:      vis,
			lineBoundary: lineBoundary,
			ignorable:    false,
		}, next, st
	}

	vis := 0
	if w > 0 {
		vis = 1
	}
	if lineBoundary == uniseg.LineCanBreak && hasLeadingCombiningMark(next) {
		lineBoundary = uniseg.LineDontBreak
	}
	return atomicCluster{
		text:         cluster,
		units:        u,
		visible:      vis,
		lineBoundary: lineBoundary,
		ignorable:    false,
	}, next, st
}

// lineSegment 表示按 UAX #14 断行边界聚合出的一个词段，分为可见主体与尾随忽略区。
type lineSegment struct {
	text           string // 完整词段切片（含尾随空白或零宽字符）。
	bodyLen        int    // 可见主体字节长度；text[bodyLen:] 为尾随空白或格式控制字符。
	start, end     int    // 词段在 Engine.Text 中的起止 UTF-8 字节偏移。
	bodyUnits      int    // 可见主体的视觉宽度单位。
	trailUnits     int    // 尾随空白的视觉宽度单位（仅同行拼接后续词段时计入）。
	visible        int    // 可见字素个数（计入 Page.Characters）。
	atParagraphEnd bool   // 是否处于自然段末尾或强制换行前。
}

// rowBuilder 将断行片段顺序累加为视觉行，同时维护连续的 UTF-8 字节边界。
// visibleBufLen 精确指向最后一个非忽略字素簇末尾，无需按码点回扫即可裁剪行尾空白，避免破坏旗帜标签簇。
type rowBuilder struct {
	rows               []Page
	buf                strings.Builder
	visibleBufLen      int
	start, end         int
	pendingStart       int // 暂存段首纯空白字节起点，确保不丢弃段首偏移也不产生前导空格。
	units              int
	visible            int
	maxUnits           int
	firstIndent        string
	trailingSoftHyphen bool
	hasContent         bool
}

// limit 返回当前行可用的视觉宽度预算；首行存在缩进时扣除统一的 indentUnits 宽度。
func (b *rowBuilder) limit() int {
	if len(b.rows) == 0 && b.firstIndent != "" {
		return max(indentUnits, b.maxUnits-indentUnits)
	}
	return b.maxUnits
}

// absorbLeadingIgnorable 把行首被跳过的空白/零宽字节并入上一行末尾，或暂存为首行起点，保持偏移连续。
func (b *rowBuilder) absorbLeadingIgnorable(start, end int) {
	if len(b.rows) > 0 {
		b.rows[len(b.rows)-1].End = end
	} else if b.pendingStart < 0 {
		b.pendingStart = start
	}
}

func (b *rowBuilder) flush(midParagraphWrap bool) {
	if !b.hasContent {
		return
	}
	if display := b.buf.String()[:b.visibleBufLen]; display != "" {
		if midParagraphWrap && b.trailingSoftHyphen {
			display += "-"
		}
		if len(b.rows) == 0 && b.firstIndent != "" {
			display = b.firstIndent + display
		}
		b.rows = append(b.rows, Page{
			Start:      b.start,
			End:        b.end,
			Text:       display,
			Characters: b.visible,
		})
	} else {
		b.absorbLeadingIgnorable(b.start, b.end)
	}
	b.buf.Reset()
	b.visibleBufLen = 0
	b.start, b.end, b.units, b.visible = 0, 0, 0, 0
	b.trailingSoftHyphen = false
	b.hasContent = false
}

func (b *rowBuilder) claimStart(fallback int) {
	if b.pendingStart >= 0 {
		b.start = b.pendingStart
		b.pendingStart = -1
	} else {
		b.start = fallback
	}
	b.hasContent = true
}

func (b *rowBuilder) addSegment(seg lineSegment) {
	if seg.bodyLen == 0 {
		if b.hasContent {
			b.buf.WriteString(seg.text)
			b.units += seg.trailUnits
			b.end = seg.end
			if strings.IndexFunc(seg.text, unicode.IsSpace) >= 0 {
				b.trailingSoftHyphen = false
			}
		} else {
			b.absorbLeadingIgnorable(seg.start, seg.end)
		}
		return
	}

	hasSoftHyphen := !seg.atParagraphEnd && endsWithSoftHyphen(seg.text[seg.bodyLen:])
	reserve := 0
	if hasSoftHyphen {
		reserve = hyphenUnits
	}

	if b.hasContent && b.units+seg.bodyUnits+reserve > b.limit() {
		b.flush(true)
	}
	if !b.hasContent && seg.bodyUnits+reserve > b.limit() {
		b.addOversized(seg, hasSoftHyphen)
		return
	}

	if !b.hasContent {
		b.claimStart(seg.start)
	}
	b.buf.WriteString(seg.text)
	b.visibleBufLen = b.buf.Len() - (len(seg.text) - seg.bodyLen)
	b.units += seg.bodyUnits + seg.trailUnits
	b.visible += seg.visible
	b.end = seg.end
	b.trailingSoftHyphen = hasSoftHyphen
}

// addOversized 处理超过单行容量的不可断段（如长 URL 或超长英文单词），按不可拆原子字素簇切分；
// 换行后跳过内部空白与零宽格式簇，尾随空白挂在末行缓冲中以保持 End 连续性。
func (b *rowBuilder) addOversized(seg lineSegment, hasSoftHyphen bool) {
	body := seg.text[:seg.bodyLen]
	trailing := seg.text[seg.bodyLen:]
	rest, state, pos := body, -1, 0
	for len(rest) > 0 {
		atom, next, newState := nextAtomicCluster(rest, state)
		cStart := seg.start + pos
		cEnd := cStart + len(atom.text)
		if !b.hasContent && atom.ignorable {
			b.absorbLeadingIgnorable(cStart, cEnd)
			rest, state, pos = next, newState, pos+len(atom.text)
			continue
		}
		reserve := 0
		if hasSoftHyphen && len(next) == 0 {
			reserve = hyphenUnits
		}
		if b.hasContent && b.units+atom.units+reserve > b.limit() {
			b.flush(true)
			if atom.ignorable {
				b.absorbLeadingIgnorable(cStart, cEnd)
				rest, state, pos = next, newState, pos+len(atom.text)
				continue
			}
		}
		if !b.hasContent {
			b.claimStart(cStart)
		}
		b.buf.WriteString(atom.text)
		if !atom.ignorable {
			b.visibleBufLen = b.buf.Len()
			b.trailingSoftHyphen = false
		}
		b.units += atom.units
		b.visible += atom.visible
		b.end = cEnd
		rest, state, pos = next, newState, pos+len(atom.text)
	}
	if len(trailing) > 0 && b.hasContent {
		b.buf.WriteString(trailing)
		b.units += seg.trailUnits
		b.end = seg.end
		b.trailingSoftHyphen = hasSoftHyphen
	}
}

// wrapParagraph 单遍按原子字素簇步进，并依据 UAX #14 断行边界聚合词段。
// 前置条件：para 已由 splitParagraphs 剥离全部内部强制换行符（\r/\n/\f/\v/NEL/LS/PS）。
// 显式跳过段首前导空白/零宽字符（保留字节起点，但不拆离组合标记基字符）。
// 当 firstIndent 非空时，首行扣减 indentUnits 预算并在显示文本前加缩进，但不改变字节偏移与字数。
func wrapParagraph(para string, baseOffset, maxUnits int, firstIndent string) []Page {
	b := rowBuilder{
		maxUnits:     maxUnits,
		pendingStart: -1,
		firstIndent:  firstIndent,
	}
	rest, state, pos := para, -1, 0
	segStart, bodyEnd := 0, 0
	bodyUnits, trailUnits, visible := 0, 0, 0
	seenVisible := false

	for len(rest) > 0 {
		atom, next, newState := nextAtomicCluster(rest, state)
		cEnd := pos + len(atom.text)
		if !seenVisible && atom.ignorable {
			if b.pendingStart < 0 {
				b.pendingStart = baseOffset
			}
			rest, state, pos = next, newState, cEnd
			segStart, bodyEnd = cEnd, cEnd
			continue
		}
		if atom.ignorable {
			trailUnits += atom.units
		} else {
			seenVisible = true
			bodyUnits += trailUnits + atom.units
			trailUnits = 0
			bodyEnd = cEnd
			visible += atom.visible
		}

		rest, state, pos = next, newState, cEnd
		if atom.lineBoundary != uniseg.LineDontBreak || len(rest) == 0 {
			b.addSegment(lineSegment{
				text:           para[segStart:cEnd],
				bodyLen:        bodyEnd - segStart,
				start:          baseOffset + segStart,
				end:            baseOffset + cEnd,
				bodyUnits:      bodyUnits,
				trailUnits:     trailUnits,
				visible:        visible,
				atParagraphEnd: len(rest) == 0,
			})
			segStart, bodyEnd = cEnd, cEnd
			bodyUnits, trailUnits, visible = 0, 0, 0
		}
	}
	b.flush(false)
	return b.rows
}

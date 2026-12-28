// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：内置四字体包络的定点视觉宽度估算与 Unicode 字符分类。

package reader

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// 视觉宽度采用定点单位（1 个全角汉字 = fullWidthUnits = 20，即 0.05 em/单位），
// 同时覆盖微软雅黑、Segoe UI 比例字宽与宋体、楷体固定半角（0.50 em）上界，避免浮点误差和软折行溢出。
const (
	tabUnits                = 4 * fullWidthUnits // 行内制表符按 DirectWrite 默认 4 em 增量制表位保守估算。
	arabHonorificUnits      = 44                 // 宽阿拉伯礼敬/长合字（ﷺ/﷽）包络宽度。
	permyriadUnits          = 32                 // 万分号 ‱（U+2031）及阿拉伯货币合字 ﷼ 接近 1.60 em。
	emojiUnits              = 28                 // Emoji 字素簇、千分号 ‰、带圈字符、补充长箭头（⟶/⟺）及技术符号（⌨/⌘）约 1.00~1.40 em。
	letterlikeNumberUnits   = 26                 // 字母样符号（℃/℉/№/™）及罗马数字（Ⅰ..Ⅻ/ⅬⅭⅮⅯ）约 1.30 em。
	wideLigatureUnits       = 24                 // 宽西里尔大写、双合字（Ǆ/ǅ/ǆ/ᾯ）、印刷连字（ﬀ..ﬆ）、宽阿拉伯字母与南亚辅音约 1.20 em。
	wideSymbolUnits         = 22                 // 破折号（—/―）、W/@、几何杂项符号（U+2500..U+27BF）及带音标大写/Titlecase 字母约 1.10 em。
	cyrillicUnits           = 21                 // 其余西里尔字母（覆盖雅黑宽小写 љ/њ/ю/щ 与宋体全角西里尔）约 1.05 em。
	fullWidthUnits          = 20                 // 全角汉字（含扩展区）、假名、谚文、注音、箭头、货币符号、M/%/&/©/®/œ 及宽空格（1.00 em）。
	lowerMUnits             = 19                 // 小写 m 约 0.95 em。
	wideUpperLatinUnits     = 17                 // 宽 ASCII 大写（A/D/G/H/N/O/Q/U）及小写 w 约 0.85 em。
	nonASCIILowerUnits      = 16                 // 其余非 ASCII 窄字符及携带组合标记的空白基字符约 0.80 em。
	upperOperatorUnits      = 15                 // 常规 ASCII 大写及宽运算符（+ = < > ^ ~）约 0.75 em。
	wideHalfUnits           = 13                 // 数字 0..9、宽 ASCII 小写（b/d/g/h/k/n/o/p/q/u）及中宽标点（_ - " \ $ ? # *）约 0.65 em。
	regularLowerUnits       = 12                 // 常规 ASCII 小写（a/c/e/s/v/x/y/z）约 0.60 em。
	halfWidthUnits          = 10                 // 窄 ASCII（i/l/j/f/r/t）、空格及窄标点（不低于宋体/楷体半角 0.50 em）。
	hyphenUnits             = wideHalfUnits      // 软连字符断行处插入可见 "-" 所需的宽度预留。
	indentUnits             = 2 * fullWidthUnits // 新自然段首行缩进宽度（约 2.00 em）。
	indentLookaheadClusters = 64                 // 判定段落中英文缩进类型时向前扫描的可见字素上限。
	cjkIndent               = "\u3000\u3000"     // 中文等全角段落使用两个全角空格缩进。
	latinIndent             = "    "             // 英文等半角段落使用四个半角空格缩进。
)

// isFullWidthAmbiguous 标记在宋体/楷体/微软雅黑等中文字体中实际呈全角或近全角宽度的歧义符号。
func isFullWidthAmbiguous(r rune) bool {
	switch r {
	case '\u2014', '\u2015', '\u2030', '\u2103', '\u2109': // — ― ‰ ℃ ℉
		return true
	}
	return width.LookupRune(r).Kind() == width.EastAsianAmbiguous
}

// isCJKOrFullWidth 判断码点是否属于中日韩文字（含扩展区、注音、谚文字母、带圈汉字）或全角标点符号区。
func isCJKOrFullWidth(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo, unicode.Yi) ||
		(r >= 0x1100 && r <= 0x11FF) || // 谚文字母 Jamo
		(r >= 0x2E80 && r <= 0x33FF) || // 中日韩部首、标点、注音、带圈汉字（㈠）及兼容符号（㎡）
		(r >= 0xFE10 && r <= 0xFE6F) || // 竖排与兼容全角标点
		(r >= 0xFF01 && r <= 0xFF60) || // 全角 ASCII
		(r >= 0xFFE0 && r <= 0xFFE6) // 全角货币与符号
}

// isEmojiCluster 识别可能回退到宽 Emoji 字形的扩展字素簇，避免把 CJK 扩展汉字误判为 Emoji。
func isEmojiCluster(cluster string, w int) bool {
	if strings.ContainsAny(cluster, "\ufe0f\u20e3") {
		return true
	}
	r, _ := utf8.DecodeRuneInString(cluster)
	if isCJKOrFullWidth(r) {
		return false
	}
	if r >= 0x1F000 && r <= 0x1FAFF {
		return true
	}
	return w >= 2
}

// isCombiningMark 判断码点是否为组合附加符号（Mn/Mc/Me）。
func isCombiningMark(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me)
}

// hasLeadingCombiningMark 判断字符串首个码点是否为组合附加符号，用于防止拆裂 "\u200b\u0301" 或 "\u200b\u093e"。
func hasLeadingCombiningMark(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r != utf8.RuneError && isCombiningMark(r)
}

// isIgnorableRune 识别空白字符与独立零宽格式控制字符（Cf），但排除 UTS #51 旗帜标签字符（U+E0000..U+E007F）。
func isIgnorableRune(r rune) bool {
	if r >= 0xE0000 && r <= 0xE007F {
		return false
	}
	return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
}

// isSpaceOrFormatCluster 判断非空扩展字素簇是否全部由空白或零宽格式字符组成。
func isSpaceOrFormatCluster(cluster string) bool {
	if cluster == "" {
		return false
	}
	for _, r := range cluster {
		if !isIgnorableRune(r) {
			return false
		}
	}
	return true
}

// endsWithSoftHyphen 判断词段尾部忽略区是否含软连字符 \u00ad 且不含空白（词内软断行点）。
func endsWithSoftHyphen(trailing string) bool {
	hasSHY := false
	for _, r := range trailing {
		if unicode.IsSpace(r) {
			return false
		}
		if r == '\u00ad' {
			hasSHY = true
		}
	}
	return hasSHY
}

// isSplitIndicVowelSign 识别水平两侧同时展宽的南亚双侧元音附标（如泰米尔 ொ/ௌ、马拉雅拉姆 ൊ/ൌ）。
func isSplitIndicVowelSign(r rune) bool {
	return (r >= 0x0BCA && r <= 0x0BCC) ||
		(r >= 0x0D4A && r <= 0x0D4C) ||
		r == 0x0BD7 || r == 0x0D57
}

// isTripleIndicVowelSign 识别在 Nirmala UI 等 Windows 字体中总宽近 2.9 em 的三部件元音附标（如泰米尔 ௌ、马拉雅拉姆 ൌ）。
func isTripleIndicVowelSign(r rune) bool {
	return r == 0x0BCC || r == 0x0D4C
}

// graphemeUnits 返回单个扩展字素的定点视觉宽度单位（1 个全角汉字 = fullWidthUnits = 20）。
func graphemeUnits(cluster string, w int) int {
	if cluster == "\t" {
		return tabUnits
	}
	r, rLen := utf8.DecodeRuneInString(cluster)
	if r >= '\u2000' && r <= '\u2003' { // En/Em Quad 与 En/Em Space
		return fullWidthUnits
	}
	if w <= 0 {
		return 0
	}
	// 先检查多码点字素簇中的南亚水平展宽元音（Mc）与包围符（Me），避免被 uniseg 的 w>=2 提前截断为 1.00/1.40 em。
	if len(cluster) > rLen && !isCJKOrFullWidth(r) && !strings.ContainsAny(cluster, "\ufe0f\u20e3") {
		extra := 0
		enclosed := false
		for _, mr := range cluster[rLen:] {
			switch {
			case unicode.Is(unicode.Me, mr):
				enclosed = true
			case isTripleIndicVowelSign(mr):
				extra += 2 * fullWidthUnits
			case isSplitIndicVowelSign(mr):
				extra += fullWidthUnits + wideHalfUnits
			case unicode.Is(unicode.Mc, mr):
				extra += wideHalfUnits
			}
		}
		if enclosed || extra > 0 {
			var base int
			if r == ' ' {
				base = nonASCIILowerUnits
			} else if r < utf8.RuneSelf {
				base = asciiUnits(r)
			} else {
				base = nonASCIIUnits(r)
			}
			if enclosed {
				base = max(base, emojiUnits)
			}
			return base + extra
		}
	}
	if w >= 3 {
		return w * halfWidthUnits
	}
	if isEmojiCluster(cluster, w) {
		return emojiUnits
	}
	if w >= 2 {
		return fullWidthUnits
	}
	if r == ' ' && len(cluster) > rLen { // 空格携带组合附加符号（如 " \u0301"）
		return nonASCIILowerUnits
	}
	if r < utf8.RuneSelf {
		return asciiUnits(r)
	}
	return nonASCIIUnits(r)
}

// asciiUnits 返回单字节 ASCII 字符在内置四字体中的包络定点宽度。
func asciiUnits(r rune) int {
	switch r {
	case 'W', '@':
		return wideSymbolUnits
	case 'M', '%', '&':
		return fullWidthUnits
	case 'm':
		return lowerMUnits
	case 'A', 'D', 'G', 'H', 'N', 'O', 'Q', 'U', 'w':
		return wideUpperLatinUnits
	case '+', '=', '<', '>', '^', '~':
		return upperOperatorUnits
	case '_', '-', '"', '\\', '$', '?', '#', '*',
		'b', 'd', 'g', 'h', 'k', 'n', 'o', 'p', 'q', 'u':
		return wideHalfUnits
	case 'a', 'c', 'e', 's', 'v', 'x', 'y', 'z':
		return regularLowerUnits
	}
	if r >= '0' && r <= '9' {
		return wideHalfUnits
	}
	if r >= 'A' && r <= 'Z' {
		return upperOperatorUnits
	}
	return halfWidthUnits
}

// nonASCIIUnits 返回非 ASCII 单宽字符在内置四字体中的包络定点宽度。
func nonASCIIUnits(r rune) int {
	switch r {
	case '\uFDFA', '\uFDFD': // ﷺ ﷽
		return arabHonorificUnits
	case '\u2031', '\uFDFC': // ‱ ﷼
		return permyriadUnits
	case '\u2030', '\uFDFB': // ‰ ﷻ
		return emojiUnits
	case 'Ю', 'Щ', 'Ш', 'Љ', 'Њ', 'Ж', 'Ф', 'М', 'Ы',
		'Æ', 'Œ', 'Ǆ', 'Ǌ', 'Ǳ', 'ǅ', 'ǈ', 'ǋ', 'ǲ', 'ǆ', 'ǉ', 'ǌ', 'ǳ', 'ᾯ',
		'ش', 'ض', 'س', 'ص':
		return wideLigatureUnits
	case 'ண', 'ஹ', 'ஊ', 'ஷ', 'ஸ', 'ஜ', 'ஶ', '௸', '௵', 'അ', 'ആ', 'ഇ', 'ഈ', 'ഉ', 'ഊ', 'എ', 'ഏ', 'ഐ', 'ഒ', 'ഓ', 'ഔ':
		return arabHonorificUnits
	case 'ஔ':
		return arabHonorificUnits + wideHalfUnits
	case '\u2014', '\u2015': // — ―
		return wideSymbolUnits
	case '©', '®', 'œ', 'æ', 'ḿ', 'ṁ', 'ɯ':
		return fullWidthUnits
	}
	switch {
	case (r >= 0x2460 && r <= 0x24FF) || (r >= 0x2600 && r <= 0x27BF) || // 带圈字符、杂项 Emoji 回退符号（☀☁☂☃☎☑☺♀♂♻）与装饰符
		(r >= 0x27F0 && r <= 0x27FF) || // 补充箭头 A（⟶/⟺）
		(r >= 0x2300 && r <= 0x23FF): // 杂项技术符号（⌨/⌘）
		return emojiUnits
	case r >= 0x2100 && r <= 0x218F: // 字母样符号（℃/℉/№/™）及罗马数字（Ⅰ..Ⅻ/ⅬⅭⅮⅯ）
		return letterlikeNumberUnits
	case (r >= 0xFB00 && r <= 0xFB06) || // 拉丁印刷连字（ﬀ..ﬆ）
		(r >= 0x2200 && r <= 0x22FF): // 数学运算符（含体积分 ∰）
		return wideLigatureUnits
	case r >= 0x2500 && r <= 0x25FF: // 框线、方块与几何图形
		return wideSymbolUnits
	case (r >= 0x20A0 && r <= 0x20CF) || (r >= 0x2190 && r <= 0x21FF): // 货币符号与基础箭头
		return fullWidthUnits
	}
	if unicode.In(r, unicode.Tamil, unicode.Malayalam) {
		return permyriadUnits
	}
	if unicode.Is(unicode.Arabic, r) {
		return fullWidthUnits
	}
	if unicode.Is(unicode.Cyrillic, r) {
		return cyrillicUnits
	}
	if width.LookupRune(r).Kind() == width.EastAsianAmbiguous {
		return fullWidthUnits
	}
	if unicode.IsUpper(r) || unicode.IsTitle(r) {
		return wideSymbolUnits
	}
	return nonASCIILowerUnits
}

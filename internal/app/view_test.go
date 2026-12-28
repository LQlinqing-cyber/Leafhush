// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：视图渲染、多语言布局和控件状态回归检查。

package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HalKlein/Leafhush/internal/library"
	"github.com/HalKlein/Leafhush/internal/reader"
	"github.com/egoist/mygo/ui"
)

// testApp 在独立临时书架中放入公共领域文本样本，避免测试接触用户真实数据。
func testApp(t *testing.T) *App {
	t.Helper()
	store, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []library.ImportedBook{{Title: "背影", Author: "朱自清", Format: "EPUB", Text: "我与父亲不相见已二年余了，我最不能忘记的是他的背影。"}, {Title: "浮生六记", Author: "沈复", Format: "EPUB", Text: "余忆童稚时，能张目对日，明察秋毫。"}, {Title: "朝花夕拾", Author: "鲁迅", Format: "TXT", Text: "我家的后面有一个很大的园，相传叫作百草园。"}} {
		if _, _, err = store.Add(b); err != nil {
			t.Fatal(err)
		}
	}
	return New(store)
}

// TestNativeViewsAcrossLanguages 检查八种界面语言下书架和设置页能够构建并显示标题。
func TestNativeViewsAcrossLanguages(t *testing.T) {
	a := testApp(t)
	for _, language := range []string{"zh-CN", "zh-TW", "en", "ja", "ko", "de", "fr", "es"} {
		for _, page := range []string{"library", "settings"} {
			t.Run(language+"/"+page, func(t *testing.T) {
				a.settings.Language = language
				a.page = page
				a.tab = "general"
				tester := ui.NewTester(a.View, 940, 680)
				if _, ok := tester.Find(a.T(map[string]string{"library": "书架", "settings": "阅读设置"}[page])); !ok {
					t.Fatal("page title missing")
				}
			})
		}
	}
}

// TestNativeDialogsAndScreenshots 检查两种主题下的页面和对话框，并按环境变量导出渲染图。
func TestNativeDialogsAndScreenshots(t *testing.T) {
	a := testApp(t)
	for _, dark := range []bool{false, true} {
		if dark {
			a.settings.Theme = "dark"
		} else {
			a.settings.Theme = "light"
		}
		for _, view := range []string{"library", "settings", "about", "import", "edit", "locate"} {
			t.Run(a.settings.Theme+"/"+view, func(t *testing.T) {
				a.modalOpen = false
				a.page = "library"
				if view == "settings" {
					a.page = view
					a.tab = "appearance"
				} else if view != "library" {
					a.modal = view
					a.modalOpen = true
					if view == "edit" {
						book := a.selectedBook()
						a.editTitle = book.Title
						a.editAuthor = book.Author
					}
				}
				tester := ui.NewTester(a.View, 940, 680)
				tester.Frame()
				if dir := os.Getenv("LEAFHUSH_SCREENSHOTS"); dir != "" {
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
					f, err := os.Create(filepath.Join(dir, a.settings.Theme+"-"+view+".png"))
					if err != nil {
						t.Fatal(err)
					}
					if err = png.Encode(f, tester.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
			})
		}
	}
}

// TestHotkeyCodec 验证默认键码可往返转换，并拒绝不完整或包含多个主键的组合。
func TestHotkeyCodec(t *testing.T) {
	for _, key := range library.DefaultSettings().Hotkeys {
		text := hotkeyString(key)
		round, err := parseHotkey(text)
		if err != nil || round != key {
			t.Fatal(text, round, err)
		}
	}
	if _, err := parseHotkey("B"); err == nil {
		t.Fatal("unmodified key accepted")
	}
	if _, err := parseHotkey("ctrl+a+b"); err == nil {
		t.Fatal("two keys accepted")
	}
}

// TestLibraryLayoutHasVisibleRows 检查书架标题和书籍行的可见几何范围，防止布局塌缩。
func TestLibraryLayoutHasVisibleRows(t *testing.T) {
	a := testApp(t)
	tester := ui.NewTester(a.View, 940, 680)
	button, ok := tester.Find("导入书籍")
	if !ok || button.Y > 130 {
		t.Fatalf("header misplaced: %+v", button)
	}
	book, ok := tester.Find("背影")
	if !ok || book.Y < 150 || book.Y > 300 || book.H < 40 {
		t.Fatalf("book row collapsed: %+v", book)
	}
}

// TestSettingSliderRetainsChangedValue 模拟操作滑块，确认新值跨重绘保留并同步写入配置。
func TestSettingSliderRetainsChangedValue(t *testing.T) {
	a := testApp(t)
	a.page = "settings"
	tester := ui.NewTester(a.View, 940, 680)
	bounds, ok := tester.Find("每行字数")
	if !ok {
		t.Fatal("slider missing")
	}
	tester.ClickAt(bounds.X+200, bounds.Y+bounds.H+26)
	tester.Frame()
	if a.settings.CharactersPerLine == 20 {
		t.Fatal("slider change was lost between frames")
	}
	_, saved := a.store.Snapshot()
	if saved.CharactersPerLine != a.settings.CharactersPerLine {
		t.Fatal("slider value not saved")
	}
}

// TestParagraphPagingToggleVisibleAndPersists 验证外观设置页「按自然段分页」开关默认开启，真实点击后可立即重排并持久化。
func TestParagraphPagingToggleVisibleAndPersists(t *testing.T) {
	a := testApp(t)
	if !a.settings.ParagraphPaging {
		t.Fatal("expected ParagraphPaging enabled by default")
	}
	a.settings.Lines = 2
	a.syncControls()
	a.engine = reader.NewWithOptions("第一段很短。\n第二段也很短。", 20, a.settings.Lines, reader.Options{ParagraphPaging: true})
	initialPages := len(a.engine.Pages)
	a.page = "settings"
	a.tab = "appearance"
	tester := ui.NewTester(a.View, 940, 680)
	bounds, ok := tester.Find("按自然段分页")
	if !ok {
		t.Fatal("paragraph paging toggle missing")
	}
	desc, dok := tester.Find("每页不跨段混排，新段首行缩进。")
	if !dok {
		t.Fatal("paragraph paging description missing")
	}
	// 点击「按自然段分页」所在行右侧的 Switch 控件，验证立即重排并持久化。
	for x := bounds.X + 200; x <= 680; x += 20 {
		tester.ClickAt(x, (bounds.Y+desc.Y+desc.H)/2)
		tester.Frame()
		if !a.settings.ParagraphPaging {
			break
		}
	}
	if a.settings.ParagraphPaging {
		t.Fatal("clicking paragraph paging switch did not toggle it off")
	}
	if len(a.engine.Pages) >= initialPages {
		t.Fatalf("expected reflow into compact pages after toggle off: before=%d after=%d", initialPages, len(a.engine.Pages))
	}
	reopened, err := library.Open(a.store.Root)
	if err != nil {
		t.Fatal(err)
	}
	_, saved := reopened.Snapshot()
	if saved.ParagraphPaging {
		t.Fatal("paragraph paging setting not persisted")
	}
}

// TestReaderPagesFitStripWidthAcrossFonts 使用真实字体排版测量，确保全部可选字体及字号范围下
// 生成的每一行都不会超出 resizeReader() 的固定内宽而触发意外软折行或裁切。
func TestReaderPagesFitStripWidthAcrossFonts(t *testing.T) {
	samples := []string{
		"“你怎么了？”她问，“没什么……”他说——“只是有点累……”——然后转身走了。",
		"Contact admin@company-worldwide.org for 100% & 50% @ discount!",
		"https://www.wikimedia.org/community/programming/minimum/maximum/summary",
		"https://www.wikimedia.org/w/index.php?title=WWWW_MMMM_%40%25%26&action=edit&section=999",
		strings.Repeat("WWWW MMMM WMWM MWMW ", 15),
		strings.Repeat("QOGD", 30),
		"——————————",
		"ⅠⅡⅢⅣⅤⅥⅦⅧⅨⅩ ①②③④⑤⑥⑦⑧⑨⑩ ←↑→↓ ★☆●○◆◇ ℃‰",
		strings.Repeat("←↑→↓↔↕⇐⇑⇒⇓⇔", 9),
		strings.Repeat("‱", 90),
		strings.Repeat("Щ", 90),
		strings.Repeat("ЉЊЏЂЋЇЄҐ", 12),
		"今天心情真好😀😀😀！来看看👨‍👩‍👧‍👦和🇨🇳👍🏽的表现吧——非常棒！再来几个😀😀😀😀😀！",
		strings.Repeat("😀", 90),
		strings.Repeat("#️⃣1️⃣2️⃣", 30),
		"CHAPTER ONE: THE HISTORY OF WORLD LITERATURE AND MODERN COMPUTING ARCHITECTURE IN PRACTICE",
		"The quick brown fox jumps over the lazy dog while reading quietly on a desktop corner.",
		"在 Go 中使用 goroutine 处理并发任务 and keep reading smoothly across lines.",
		strings.Repeat("good book unbounded happiness ", 10),
		"A good book quietly opened on a sunny afternoon brings deep peace and unbounded happiness to every reader looking for comfort.",
		strings.Repeat("1000000000 + 2000000000 = 3000000000 ", 5),
		strings.Repeat("background queue 任务 ", 8),
		"https://github.com/HalKlein/Leafhush/commit/b3db8df0123456789abcdefabcdef0123456789",
		"sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		strings.Repeat("ⅬⅭⅮⅯⅺⅻ", 20),
		strings.Repeat("⓪❶❷❸❹❺❻❼❽❾❿ⒶⒷⒸⒹ", 6),
		strings.Repeat("■□▲△◆◇○●★☆", 12),
		strings.Repeat("љњџђћющшжфмы", 10),
		strings.Repeat("ŴÖÑÔÆŒ", 20),
		strings.Repeat("ﬀﬁﬂﬃﬄ", 20),
		strings.Repeat("©®™№℃℉", 20),
		"Welcome to England 🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F and Scotland!",
		"col1\tcol2\tcol3\tcol4\tcol5\tcol6",
		strings.Repeat("𠀀", 40),
		strings.Repeat("ㄅ", 40),
		strings.Repeat("㈠", 40),
		"xxxxxxxxxx inter\u00adnationalization and localization",
		"திருவள்ளுவர் இயற்றிய திருக்குறள் உலகப் பொதுமறை என்று போற்றப்படும் இணையற்ற தமிழ் இலக்கியமாகும்.",
		"മലയാളം കേരളത്തിലെ പ്രധാന ഭാഷയും ഇന്ത്യയിലെ ശ്രേഷ്ഠഭാഷകളിൽ ഒന്നുമാണ്.",
		strings.Repeat("கௌ", 10),
		strings.Repeat("ǅǆǌᾯ", 20),
		strings.Repeat("ḿṁɯœ", 30),
		"ش ش ش ش ش ش ش ش ش ش ش ش",
		strings.Repeat("﷼", 20),
		strings.Repeat("⟶⟺⌨⌘∰", 20),
		"அண்ணா கண்ணன் ஔ ஊ ஹ",
		"அஆஇஈஉஊஎஏஐஒஓஔ",
		strings.Repeat("☀☁☂☃☎☑☺♀♂♻ ", 8),
		strings.Repeat("ǲǳ", 30),
	}
	fonts := []string{"Microsoft YaHei UI", "SimSun", "KaiTi", "Segoe UI"}
	for _, family := range fonts {
		for _, fontSize := range []float32{10, 12, 16, 32} {
			font := ui.Font{Family: family, Size: fontSize, LineHeight: 1.7}
			for _, chars := range []int{10, 15, 20, 40, 80} {
				// 窗口宽 = chars*fontSize + 24（app.go resizeReader），ReaderView 左右 Padding(4, 8) 共 16px，
				// 故单行文字可用内宽 = chars*fontSize + 8。
				innerW := float32(chars)*fontSize + 8
				for _, paragraphPaging := range []bool{false, true} {
					for _, sample := range samples {
						e := reader.NewWithOptions(sample, chars, 2, reader.Options{ParagraphPaging: paragraphPaging})
						for _, page := range e.Pages {
							for _, line := range strings.Split(page.Text, "\n") {
								layout := ui.ShapeText(line, font, 0)
								w, _ := layout.Size()
								if w > innerW {
									t.Errorf("overflow font=%q size=%.0f chars=%d para=%t width=%.1f>%.1f line=%q", family, fontSize, chars, paragraphPaging, w, innerW, line)
								}
								if lines := len(ui.ShapeText(line, font, innerW).Lines()); lines > 1 {
									t.Errorf("soft-wrap font=%q size=%.0f chars=%d para=%t lines=%d innerW=%.1f line=%q", family, fontSize, chars, paragraphPaging, lines, innerW, line)
								}
							}
						}
					}
				}
			}
		}
	}
}

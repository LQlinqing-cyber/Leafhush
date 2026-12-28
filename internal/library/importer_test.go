// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：导入、编码、书架恢复与原文件保留检查。

package library

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// TestImportEncodingsAndDiscovery 覆盖常见文本编码、嵌套目录、路径去重和扫描取消。
func TestImportEncodingsAndDiscovery(t *testing.T) {
	root := t.TempDir()
	gb, _ := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("你好，世界"))
	cases := []struct {
		name string
		b    []byte
		want string
	}{{"utf8", []byte("\xef\xbb\xbf你好\r\n 世界"), "你好\n世界"}, {"gbk", gb, "你好，世界"}, {"utf16", []byte{0xff, 0xfe, 0x60, 0x4f, 0x7d, 0x59}, "你好"}, {"utf32", []byte{0, 0, 0xfe, 0xff, 0, 0, 0x4f, 0x60}, "你"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(root, tc.name+".txt")
			os.WriteFile(path, tc.b, 0600)
			book, err := Import(path)
			if err != nil || book.Text != tc.want {
				t.Fatalf("%q %v", book.Text, err)
			}
		})
	}
	os.Mkdir(filepath.Join(root, "nested"), 0700)
	os.WriteFile(filepath.Join(root, "nested", "book.TXT"), []byte("正文"), 0600)
	os.WriteFile(filepath.Join(root, "notes.md"), []byte("ignore"), 0600)
	paths, errs := Discover(context.Background(), []string{root, filepath.Join(root, "nested", "book.TXT")})
	if len(errs) != 0 || len(paths) != 5 {
		t.Fatalf("%v %v", paths, errs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, errs = Discover(ctx, []string{root})
	if len(errs) == 0 {
		t.Fatal("cancellation lost")
	}
}

// makeEPUB 在临时目录构造最小 EPUB，便于精确控制章节顺序和不可信资源路径。
func makeEPUB(t *testing.T, items map[string]string) string {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, text := range items {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(text))
	}
	z.Close()
	p := filepath.Join(t.TempDir(), "book.epub")
	os.WriteFile(p, out.Bytes(), 0600)
	return p
}

// TestEPUBSpineAndUntrustedPaths 验证正文遵循 spine 顺序，跳过脚本并拒绝外部章节。
func TestEPUBSpineAndUntrustedPaths(t *testing.T) {
	items := map[string]string{"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/book.opf"/></rootfiles></container>`, "OEBPS/book.opf": `<package xmlns:dc="http://purl.org/dc/elements/1.1/"><metadata><dc:title>测试书</dc:title><dc:creator>作者</dc:creator></metadata><manifest><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/><itemref idref="b"/></spine></package>`, "OEBPS/a.xhtml": "<html><head><title>秘密</title></head><body><p>第一章 &amp; 你好</p><script>坏内容</script></body></html>", "OEBPS/b.xhtml": "<body><p>第二章</p></body>"}
	book, err := Import(makeEPUB(t, items))
	if err != nil {
		t.Fatal(err)
	}
	if book.Title != "测试书" || book.Author != "作者" || book.Text != "第一章 & 你好\n第二章" {
		t.Fatalf("%+v", book)
	}
	items["OEBPS/book.opf"] = strings.ReplaceAll(items["OEBPS/book.opf"], "a.xhtml", "https://bad.example/a.xhtml")
	if _, err = Import(makeEPUB(t, items)); err == nil {
		t.Fatal("external chapter accepted")
	}
}

// TestStoreDedupPositionsAndRecovery 检查内容去重、阅读位置持久化、非法 ID 和损坏索引备份。
func TestStoreDedupPositionsAndRecovery(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	book, added, err := s.Add(ImportedBook{Title: "书", Format: "TXT", Text: "文本内容"})
	if err != nil || !added {
		t.Fatal(err)
	}
	same, added, err := s.Add(ImportedBook{Title: "另一个文件名", Text: "文本内容"})
	if err != nil || added || same.ID != book.ID {
		t.Fatal("dedup failed")
	}
	if err = s.Update(book.ID, func(b *Book) { b.Position = 3 }); err != nil {
		t.Fatal(err)
	}
	again, err := Open(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	books, _ := again.Snapshot()
	if len(books) != 1 || books[0].Position != 3 {
		t.Fatal(books)
	}
	if _, err = s.ReadText("../outside"); err == nil {
		t.Fatal("unsafe ID accepted")
	}
	os.WriteFile(filepath.Join(s.Root, "state.json"), []byte("{broken"), 0600)
	recovered, err := Open(s.Root)
	if err != nil || recovered.Warning == "" {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(filepath.Join(s.Root, "state.json.corrupt-*"))
	if len(backups) != 1 {
		t.Fatal("missing backup")
	}
}

// TestMetadataCoverRemovalAndOriginalSafety 检查元数据、封面、读完状态及移除时的原文件保留。
func TestMetadataCoverRemovalAndOriginalSafety(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "original.txt")
	if err := os.WriteFile(original, []byte("原始内容"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "library"))
	if err != nil {
		t.Fatal(err)
	}
	book, _, err := s.Add(ImportedBook{Title: "原标题", Text: "原始内容", SourcePath: original})
	if err != nil {
		t.Fatal(err)
	}
	coverPath := filepath.Join(root, "cover.png")
	im := image.NewRGBA(image.Rect(0, 0, 8, 12))
	im.Set(0, 0, color.RGBA{80, 100, 90, 255})
	f, err := os.Create(coverPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = LoadCover(coverPath); err != nil {
		t.Fatal(err)
	}
	if err = s.SetCover(book.ID, coverPath); err != nil {
		t.Fatal(err)
	}
	if err = s.Update(book.ID, func(b *Book) { b.Title = "新标题"; b.Author = "作者"; b.Finished = true; b.Position = b.Bytes }); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	books, _ := reopened.Snapshot()
	if books[0].Title != "新标题" || !books[0].Cover || books[0].Progress() != 100 {
		t.Fatal(books)
	}
	if err = s.ClearCover(book.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.ClearCover(book.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Remove(book.ID); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(original); err != nil || string(b) != "原始内容" {
		t.Fatal("original modified", err)
	}
	if _, err = os.Stat(s.TextPath(book.ID)); !os.IsNotExist(err) {
		t.Fatal("managed copy not removed", err)
	}
}

// TestParagraphPagingSettingDefaultsAndPersistence 验证旧版索引缺失字段时默认开启，且修改可持久化。
func TestParagraphPagingSettingDefaultsAndPersistence(t *testing.T) {
	root := t.TempDir()
	legacy := `{"schema":1,"settings":{"language":"zh-CN","theme":"light","charactersPerLine":20,"lines":1},"books":[]}`
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	_, settings := s.Snapshot()
	if !settings.ParagraphPaging {
		t.Fatal("legacy state should default ParagraphPaging to true")
	}
	settings.ParagraphPaging = false
	if err := s.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	_, saved := reopened.Snapshot()
	if saved.ParagraphPaging {
		t.Fatal("ParagraphPaging=false was not persisted")
	}
}

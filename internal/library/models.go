// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：书籍元数据、持久化设置与默认值校验。

// Package library 提供书籍导入、托管副本及本地书架持久化。
package library

import (
	"encoding/hex"
	"math"
	"time"
)

// Book 保存一本书的元数据和阅读进度；正文、封面分别存放在托管目录。
type Book struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Author     string    `json:"author"`
	Format     string    `json:"format"`
	SourcePath string    `json:"sourcePath"` // 原始文件路径，仅用于定位，不用于删除原文件。
	Hash       string    `json:"hash"`       // 规范化正文的 SHA-256，用于跨文件名去重。
	Bytes      int       `json:"bytes"`      // 托管正文的 UTF-8 字节长度。
	Characters int       `json:"characters"` // 正文的 Unicode 码点数量，不等同于排版字素数。
	Position   int       `json:"position"`   // UTF-8 字节偏移；重新排版时据此定位所在段。
	Finished   bool      `json:"finished"`
	Cover      bool      `json:"cover"`
	ImportedAt time.Time `json:"importedAt"`
	LastReadAt time.Time `json:"lastReadAt,omitempty"`
}

// Progress 返回 0～100 的阅读百分比；Finished 优先于当前位置的计算结果。
func (b Book) Progress() float64 {
	if b.Finished {
		return 100
	}
	if b.Bytes == 0 {
		return 0
	}
	return math.Min(100, 100*float64(b.Position)/float64(b.Bytes))
}

// Hotkey 使用 Windows 修饰键位掩码和虚拟键码保存全局快捷键。
// Modifiers 中 Alt、Ctrl、Shift、Super 分别对应 1、2、4、8。
type Hotkey struct {
	Modifiers uint32 `json:"modifiers"`
	Key       uint32 `json:"key"`
}

// Settings 是持久化的用户配置。UI 控件草稿和定时器状态不写入此结构。
// 透明度取值为 0～1，ReaderX / ReaderY 使用 MyGo 窗口坐标。
type Settings struct {
	Language          string            `json:"language"`
	Theme             string            `json:"theme"`
	Tagline           string            `json:"tagline"`
	FontFamily        string            `json:"fontFamily"`
	FontSize          float64           `json:"fontSize"`
	CharactersPerLine int               `json:"charactersPerLine"`
	Lines             int               `json:"lines"`
	ParagraphPaging   bool              `json:"paragraphPaging"`
	BackgroundOpacity float64           `json:"backgroundOpacity"`
	TextOpacity       float64           `json:"textOpacity"`
	TextColor         string            `json:"textColor"`
	AutoSpeed         int               `json:"autoSpeed"`
	AutoRead          bool              `json:"autoRead"`
	AutoHideMain      bool              `json:"autoHideMain"`
	AutoCheckUpdates  bool              `json:"autoCheckUpdates"`
	StartHidden       bool              `json:"startHidden"`
	Topmost           bool              `json:"topmost"`
	Locked            bool              `json:"locked"`
	ReaderX           int               `json:"readerX"`
	ReaderY           int               `json:"readerY"`
	CurrentBookID     string            `json:"currentBookId"`
	Hotkeys           map[string]Hotkey `json:"hotkeys"`
}

// DefaultSettings 为首次运行提供简体中文、透明阅读条和默认快捷键。
// 每次调用均创建独立的 Hotkeys 映射，避免多个配置实例互相修改。
func DefaultSettings() Settings {
	return Settings{Language: "zh-CN", Theme: "light", Tagline: "把零碎的时间，留给喜欢的文字。", FontFamily: "Microsoft YaHei UI", FontSize: 12, CharactersPerLine: 20, Lines: 1, ParagraphPaging: true, TextOpacity: .85, TextColor: "#667085", AutoSpeed: 5, AutoHideMain: true, AutoCheckUpdates: true, Topmost: true, ReaderX: 180, ReaderY: 80, Hotkeys: map[string]Hotkey{
		"previous": {3, 0x21}, "next": {3, 0x22}, "boss": {3, 0x42}, "library": {3, 0x48}, "auto": {3, 0x41},
	}}
}

// Validate 修正越界值、非法颜色和缺失快捷键，适用于磁盘加载及保存前。
// 快捷键之间是否重复、是否被系统占用，由应用层注册时检查。
func (s *Settings) Validate() {
	validLanguage := false
	for _, language := range []string{"zh-CN", "zh-TW", "en", "ja", "ko", "de", "fr", "es"} {
		if s.Language == language {
			validLanguage = true
		}
	}
	if !validLanguage {
		s.Language = "zh-CN"
	}
	if s.Theme != "dark" && s.Theme != "light" {
		s.Theme = "light"
	}
	if math.IsNaN(s.FontSize) || math.IsInf(s.FontSize, 0) {
		s.FontSize = 12
	}
	s.FontSize = math.Max(10, math.Min(32, s.FontSize))
	s.CharactersPerLine = max(10, min(80, s.CharactersPerLine))
	s.Lines = max(1, min(5, s.Lines))
	s.AutoSpeed = max(1, min(30, s.AutoSpeed))
	if math.IsNaN(s.BackgroundOpacity) {
		s.BackgroundOpacity = 0
	}
	if math.IsNaN(s.TextOpacity) {
		s.TextOpacity = .85
	}
	s.BackgroundOpacity = math.Max(0, math.Min(1, s.BackgroundOpacity))
	s.TextOpacity = math.Max(.2, math.Min(1, s.TextOpacity))
	if len(s.TextColor) != 7 || s.TextColor[0] != '#' {
		s.TextColor = "#667085"
	}
	if _, err := hex.DecodeString(s.TextColor[1:]); err != nil {
		s.TextColor = "#667085"
	}
	if s.FontFamily == "" {
		s.FontFamily = "Microsoft YaHei UI"
	}
	defaults := DefaultSettings()
	if s.Hotkeys == nil {
		s.Hotkeys = defaults.Hotkeys
	}
	for name, key := range defaults.Hotkeys {
		if h, ok := s.Hotkeys[name]; !ok || h.Key == 0 || h.Modifiers == 0 {
			s.Hotkeys[name] = key
		}
	}
}

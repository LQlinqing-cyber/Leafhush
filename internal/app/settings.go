// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：设置控件、自动保存和阅读效果预览。

package app

import (
	"fmt"

	"github.com/HalKlein/Leafhush/internal/i18n"
	"github.com/HalKlein/Leafhush/internal/library"
	"github.com/HalKlein/Leafhush/internal/reader"
	"github.com/HalKlein/Leafhush/internal/update"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// settingControls 保存需要跨重绘帧保留的控件值，不能用局部变量代替。
type settingControls struct {
	Chars, Lines, Background, Opacity, Speed float64
	Color                                    ui.Color
}

// syncControls 将配置同步到滑块和颜色控件，供初始化、恢复默认和屏幕取色使用。
func (a *App) syncControls() {
	a.controls = settingControls{float64(a.settings.CharactersPerLine), float64(a.settings.Lines), a.settings.BackgroundOpacity * 100, a.settings.TextOpacity * 100, float64(a.settings.AutoSpeed), ui.Hex(a.settings.TextColor)}
}

// settingsView 为设置内容预留滚动条空间，右侧显示阅读效果预览。
func (a *App) settingsView(c *ui.Context) {
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, a.T("阅读设置")).FontSize(24).FontWeight(600)
			a.muted(c, a.T("找到适合自己的阅读节奏。"))
		})
		a.muted(c, a.T("更改自动保存"))
	})
	ui.Row(c).Gap(5).Children(func() {
		for _, tab := range []struct{ key, label string }{{"appearance", "外观"}, {"reading", "自动阅读"}, {"window", "窗口"}, {"general", "通用"}, {"hotkeys", "快捷键"}} {
			variant := action.Text
			if a.tab == tab.key {
				variant = action.Filled
			}
			if a.button(c.Key(tab.key), tab.label, variant).Clicked() {
				a.tab = tab.key
			}
		}
	})
	a.divider(c)
	ui.Row(c).Grow(1).Basis(0).MinHeight(0).Gap(28).AlignItems(ui.Stretch).Children(func() {
		ui.Scroll(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			// MyGo 的滚动条叠加在内容上，需同时预留滑块宽度及悬停时的命中区域。
			// 左侧的小留白用于避免设置滑块的圆角手柄被滚动容器裁切。
			ui.Column(c).FillWidth().Gap(17).Padding(4, 24, 12, 4).Children(func() { a.settingsFields(c) })
		})
		ui.Column(c).Width(224).Shrink(0).Gap(14).Padding(0, 0, 0, 24).Border(1, theme.TokensOf(c).BorderSecondary).BorderWidth(0, 0, 0, 1).Children(func() {
			a.muted(c, a.T("实时预览"))
			ui.Box(c).FillWidth().MinHeight(135).Radius(10).Background(theme.TokensOf(c).FillQuaternary).Padding(18).Children(func() {
				preview := a.T("阳光落在窗边，翻过一页，时间便慢了下来。")
				if a.settings.ParagraphPaging {
					preview = reader.ParagraphIndent(preview) + preview
				}
				ui.Text(c, preview).Font(a.settings.FontFamily).FontSize(float32(a.settings.FontSize)).LineHeight(1.8).TextColor(ui.Hex(a.settings.TextColor).Alpha(float32(a.settings.TextOpacity))).MaxLines(a.settings.Lines)
			})
			a.muted(c, a.T("阅读条只留下文字。"))
			a.muted(c, a.T("拖动移动，滚轮翻页，双击隐藏。"))
			if a.button(c, "预览悬浮阅读", action.Default).FillWidth().Clicked() {
				a.startReading(a.resumeBook(), -1)
			}
			a.divider(c)
			a.muted(c, a.T("快速隐藏 / 恢复"))
			display.Hotkey(c, hotkeyString(a.settings.Hotkeys["boss"]), display.HotkeyProps{Compact: true, Size: theme.Small})
		})
	})
}
func (a *App) settingSlider(c *ui.Context, label string, value *float64, lo, hi, step float64, unit string) bool {
	ui.Row(c).Justify(ui.SpaceBetween).Children(func() { ui.Text(c, a.T(label)).FontSize(12); a.muted(c, fmt.Sprintf("%.0f %s", *value, a.T(unit))) })
	return choice.Slider(c, value, choice.SliderProps{Min: lo, Max: hi, Step: step}).Label(a.T(label)).Changed()
}
func (a *App) settingSwitch(c *ui.Context, label, description string, on *bool) bool {
	changed := false
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, a.T(label)).FontSize(12)
			if description != "" {
				a.muted(c, a.T(description))
			}
		})
		changed = choice.Switch(c, on, choice.SwitchProps{Size: theme.Small}).Label(a.T(label)).Changed()
	})
	return changed
}

// settingsFields 按标签页构建控件；值变化后保存，影响排版的选项另行触发 reflow。
func (a *App) settingsFields(c *ui.Context) {
	changed, reflow := false, false
	switch a.tab {
	case "appearance":
		ui.Text(c, a.T("字体")).FontSize(12)
		changed = field.Select(c, &a.settings.FontFamily, field.SelectProps{Options: []field.SelectOption{{Value: "Microsoft YaHei UI", Label: a.T("微软雅黑")}, {Value: "SimSun", Label: a.T("宋体")}, {Value: "KaiTi", Label: a.T("楷体")}, {Value: "Segoe UI", Label: "Segoe UI"}}}).Changed() || changed
		if a.settingSlider(c.Key("font"), "字号", &a.settings.FontSize, 10, 32, 1, "px") {
			changed = true
			reflow = true
		}
		if a.settingSlider(c.Key("chars"), "每行字数", &a.controls.Chars, 10, 80, 1, "字") {
			a.settings.CharactersPerLine = int(a.controls.Chars)
			changed = true
			reflow = true
		}
		if a.settingSlider(c.Key("lines"), "显示行数", &a.controls.Lines, 1, 5, 1, "行") {
			a.settings.Lines = int(a.controls.Lines)
			changed = true
			reflow = true
		}
		if a.settingSwitch(c.Key("paragraph"), "按自然段分页", "每页不跨段混排，新段首行缩进。", &a.settings.ParagraphPaging) {
			changed = true
			reflow = true
		}
		if a.settingSlider(c.Key("bg"), "背景不透明度", &a.controls.Background, 0, 100, 1, "%") {
			a.settings.BackgroundOpacity = a.controls.Background / 100
			changed = true
		}
		if a.settingSlider(c.Key("fg"), "文字不透明度", &a.controls.Opacity, 20, 100, 1, "%") {
			a.settings.TextOpacity = a.controls.Opacity / 100
			changed = true
		}
		ui.Text(c, a.T("文字颜色")).FontSize(12)
		ui.Row(c).Gap(8).Children(func() {
			if choice.ColorPicker(c, &a.controls.Color, choice.ColorPickerProps{}).Changed() {
				color := a.controls.Color
				a.settings.TextColor = fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B)
				changed = true
			}
			if a.button(c, "屏幕取色", action.Default).Clicked() {
				a.startColorPick()
			}
		})
		if a.button(c, "恢复默认外观", action.Text).Clicked() {
			defaults := library.DefaultSettings()
			a.settings.FontFamily = defaults.FontFamily
			a.settings.FontSize = defaults.FontSize
			a.settings.CharactersPerLine = defaults.CharactersPerLine
			a.settings.Lines = defaults.Lines
			a.settings.ParagraphPaging = defaults.ParagraphPaging
			a.settings.BackgroundOpacity = defaults.BackgroundOpacity
			a.settings.TextOpacity = defaults.TextOpacity
			a.settings.TextColor = defaults.TextColor
			a.syncControls()
			changed = true
			reflow = true
		}
	case "reading":
		if a.settingSwitch(c, "自动阅读", "按实际字数停留，到末尾自动暂停。", &a.settings.AutoRead) {
			changed = true
			a.stopAuto(false)
			a.scheduleAuto()
		}
		if a.settingSlider(c, "阅读速度", &a.controls.Speed, 1, 30, 1, "字 / 秒") {
			a.settings.AutoSpeed = int(a.controls.Speed)
			changed = true
			a.stopAuto(false)
			a.scheduleAuto()
		}
		a.muted(c, a.T("隐藏阅读条时暂停计时，恢复后接着读。"))
	case "window":
		changed = a.settingSwitch(c.Key("autohide"), "开始阅读时自动隐藏主界面", "默认开启。关闭后，书架与阅读条同时保留。", &a.settings.AutoHideMain) || changed
		changed = a.settingSwitch(c.Key("startup"), "启动时隐藏主界面", "通过快捷键或托盘打开，不设置开机启动。", &a.settings.StartHidden) || changed
		if a.settingSwitch(c.Key("top"), "阅读条始终置顶", "切换到其他窗口时依然可见。", &a.settings.Topmost) {
			changed = true
			if a.strip != nil {
				a.strip.SetAlwaysOnTop(a.settings.Topmost)
			}
		}
		changed = a.settingSwitch(c.Key("lock"), "锁定阅读条位置", "锁定后不响应拖动。", &a.settings.Locked) || changed
		if a.button(c, "移回主屏幕", action.Default).Clicked() && a.strip != nil {
			display := mygo.Screen.PrimaryDisplay()
			a.strip.SetPosition(display.WorkArea.X+40, display.WorkArea.Y+80)
		}
	case "general":
		ui.Text(c, a.T("界面语言")).FontSize(12)
		options := make([]field.SelectOption, len(i18n.Languages))
		for i, language := range i18n.Languages {
			options[i] = field.SelectOption{Value: language.Code, Label: language.Name}
		}
		if field.Select(c, &a.settings.Language, field.SelectProps{Options: options}).Label(a.T("界面语言")).Changed() {
			changed = true
			mygo.App.SetLocale(localeTag(a.settings.Language))
			a.rebuildTray()
		}
		a.muted(c, a.T("切换后立即生效，书籍内容保持原文。"))
		a.divider(c)
		changed = a.settingSwitch(c, "启动时检查新版本", "每次启动时在后台检测，可随时关闭。", &a.settings.AutoCheckUpdates) || changed
		a.divider(c)
		ui.Text(c, a.T("版本与更新")).FontWeight(500)
		a.muted(c, "v"+update.Version)
		if a.button(c, "关于与更新", action.Default).Clicked() {
			a.openModal("about")
		}
	case "hotkeys":
		a.hotkeyFields(c)
	}
	if changed {
		a.saveSettings()
		if reflow {
			a.reflow()
		}
		a.invalidate()
	}
}

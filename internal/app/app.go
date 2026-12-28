// Copyright (c) 2026 HalKlein.
// SPDX-License-Identifier: MIT
//
// 作者：HalKlein
// 文件职责：应用生命周期、书架操作和后台任务协调。

// Package app 实现拾页的原生界面、阅读会话和应用生命周期。
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/HalKlein/Leafhush/internal/assets"
	"github.com/HalKlein/Leafhush/internal/i18n"
	"github.com/HalKlein/Leafhush/internal/library"
	"github.com/HalKlein/Leafhush/internal/platform"
	"github.com/HalKlein/Leafhush/internal/reader"
	"github.com/HalKlein/Leafhush/internal/update"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// App 持有窗口、视图草稿及阅读会话状态。这些状态只在 MyGo 主线程上读写。
// 导入、搜索和网络请求可以在后台执行，但结果必须通过 main.Update 回到主线程；
// 后台任务访问书架时使用 Store 自身的锁，不直接修改 books 或 settings。
type App struct {
	store               *library.Store
	settings            library.Settings
	books               []library.Book
	main, strip, picker *mygo.Window
	tray                *mygo.Tray
	// selected 是书架当前选中的书，active 是阅读条正在显示的书，两者可以不同。
	page, tab, selected, active string
	filter, query, taglineDraft string
	taglineEditing              bool
	engine                      *reader.Engine
	pageIndex                   int
	visible                     bool
	quitting                    bool
	// 自动阅读的等待状态仅存在于内存；隐藏时保留剩余时长，旧回调由代数作废。
	autoTimer      *time.Timer
	autoGeneration uint64
	autoDue        time.Time
	autoRemaining  time.Duration
	modal          string
	modalOpen      bool
	// 编辑草稿和控件绑定值必须跨帧保留，不能在 View 中临时声明后取地址。
	editTitle, editAuthor, editCover string
	editClearCover                   bool
	editPreview                      ui.ImageSource
	searchPerformed                  bool
	searchHits                       []reader.Hit
	searchEngine                     *reader.Engine
	searchCancel                     context.CancelFunc
	searchGeneration                 int
	// 后台导入只通过主线程回调更新这些进度字段，界面无需为它们另加锁。
	importing                              bool
	importCancel                           context.CancelFunc
	importReady                            []string
	importErrors                           []string
	importDone, importAdded, importSkipped int
	importCurrent                          string
	updateBusy                             bool
	updateResult                           update.Result
	updateError                            string
	checkCancel                            context.CancelFunc
	notice                                 string
	noticeUntil                            time.Time
	hotkeyDraft                            map[string]*string
	registered                             map[string]string
	recordingHotkeys                       bool
	controls                               settingControls
	// 界面缓存避免每次重绘读盘；修改封面或阅读位置时由相关操作主动失效。
	coverImages   map[string]ui.ImageSource
	icon          ui.ImageSource
	lastWheel     time.Time
	readerDrag    readerDrag
	pickerSession *colorPickSession
	sample        platform.Sample
	excerpts      map[string]string
	readyPaths    []string
}

// New 从书架快照创建应用状态；原生窗口和全局快捷键延迟到 Ready 初始化。
func New(store *library.Store) *App {
	books, settings := store.Snapshot()
	icon, _ := ui.DecodeImage(assets.Icon)
	a := &App{store: store, settings: settings, books: books, page: "library", tab: "appearance", coverImages: map[string]ui.ImageSource{}, excerpts: map[string]string{}, icon: icon, registered: map[string]string{}}
	if len(books) > 0 {
		a.selected = books[0].ID
		for _, book := range books {
			if book.ID == settings.CurrentBookID {
				a.selected = book.ID
			}
		}
	}
	a.resetHotkeyDraft()
	a.syncControls()
	return a
}

// T 使用当前界面语言查找文案，供视图与主线程上的反馈消息统一调用。
func (a *App) T(key string, args ...any) string { return i18n.Text(a.settings.Language, key, args...) }
func (a *App) book(id string) *library.Book {
	for i := range a.books {
		if a.books[i].ID == id {
			return &a.books[i]
		}
	}
	return nil
}
func (a *App) selectedBook() *library.Book { return a.book(a.selected) }

// refresh 重新取得书架快照并按最近阅读、导入时间排序，同时修正失效的选择。
func (a *App) refresh() {
	a.books, _ = a.store.Snapshot()
	sort.SliceStable(a.books, func(i, j int) bool {
		left, right := a.books[i], a.books[j]
		if !left.LastReadAt.Equal(right.LastReadAt) {
			return left.LastReadAt.After(right.LastReadAt)
		}
		return left.ImportedAt.After(right.ImportedAt)
	})
	if a.selectedBook() == nil && len(a.books) > 0 {
		a.selected = a.books[0].ID
	}
}
func (a *App) invalidate() {
	if a.main != nil {
		a.main.Invalidate()
	}
	if a.strip != nil {
		a.strip.Invalidate()
	}
}
func (a *App) notify(text string) {
	a.notice = text
	a.noticeUntil = time.Now().Add(5 * time.Second)
	a.invalidate()
}
func (a *App) fail(err error) {
	if err != nil {
		a.notify(a.T("操作失败") + ": " + err.Error())
	}
}
func (a *App) saveSettings() {
	a.settings.Validate()
	if err := a.store.SaveSettings(a.settings); err != nil {
		a.fail(err)
	}
}

// Ready 在 MyGo 就绪后的主线程上创建窗口、托盘和快捷键，并处理启动参数。
// 关闭书架只隐藏窗口；真正退出时统一取消后台任务、定时器和快捷键。
func (a *App) Ready(paths []string) {
	mygo.App.SetLocale(localeTag(a.settings.Language))
	a.main = mygo.NewWindow(mygo.WindowOptions{Title: "拾页 · Leafhush", Width: 940, Height: 680, MinWidth: 760, MinHeight: 580, Hidden: a.settings.StartHidden, TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true, BackgroundColor: "#ffffff", StateKey: "library", Content: ui.View(a.View)})
	_ = a.main.SetIcon(assets.Icon)
	a.main.OnClose(func(event *mygo.CloseEvent) {
		if !a.quitting {
			event.PreventDefault()
			a.main.Hide()
		}
	})
	a.main.OnFileDrop(func(event *mygo.FileDropEvent) { a.discover(event.Paths) })
	a.main.OnBlur(func() {
		if a.recordingHotkeys {
			a.recordingHotkeys = false
			if err := a.bindHotkeys(a.settings.Hotkeys); err != nil {
				a.fail(err)
			}
		}
	})
	a.strip = mygo.NewWindow(mygo.WindowOptions{Title: "Leafhush Reader", Hidden: true, Width: 400, Height: 80, X: a.settings.ReaderX, Y: a.settings.ReaderY, Frameless: true, Transparent: true, BackgroundColor: "#00000000", DisableResize: true, DisableMaximize: true, DisableMinimize: true, DisableShadow: true, SkipTaskbar: true, AlwaysOnTop: a.settings.Topmost, Content: ui.View(a.ReaderView)})
	platform.NoActivate(a.strip.NativeHandle())
	a.strip.OnClose(func(event *mygo.CloseEvent) {
		if !a.quitting {
			event.PreventDefault()
			a.hideAll()
		}
	})
	a.strip.OnMove(func() {
		x, y := a.strip.Position()
		a.settings.ReaderX, a.settings.ReaderY = x, y
		// 拖动期间只更新内存，松开由 readerTextInput 保存，避免逐帧刷新磁盘。
		if !a.readerDrag.active {
			a.saveSettings()
		}
	})
	mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		a.quitting = true
		if a.importCancel != nil {
			a.importCancel()
		}
		if a.searchCancel != nil {
			a.searchCancel()
		}
		if a.checkCancel != nil {
			a.checkCancel()
		}
		a.finishColorPick(a.pickerSession, "", nil, false)
		a.stopAuto(false)
		a.saveSettings()
		mygo.GlobalShortcut.UnregisterAll()
	})
	mygo.Screen.OnDisplaysChanged(func() {
		if a.pickerSession != nil {
			a.pickerSession.displays = pickerDisplays()
		}
	})
	a.rebuildTray()
	if err := a.bindHotkeys(a.settings.Hotkeys); err != nil {
		a.fail(err)
		a.main.Show()
	}
	if a.store.Warning != "" {
		a.notify(a.store.Warning)
	}
	if a.settings.AutoCheckUpdates {
		a.checkUpdates()
	}
	paths = append(paths, a.readyPaths...)
	if len(paths) > 0 {
		a.showMain()
		a.discover(paths)
	}
}
func localeTag(tag string) string {
	switch tag {
	case "zh-CN":
		return "zh-Hans"
	case "zh-TW":
		return "zh-Hant"
	}
	return tag
}
func (a *App) showMain() {
	if a.main == nil {
		return
	}
	a.main.Show()
	a.main.Focus()
	a.main.Invalidate()
}
func (a *App) openModal(kind string) { a.modal = kind; a.modalOpen = true; a.showMain() }

// hideAll 同时收起主界面、阅读条和取色窗口，并保留自动阅读的剩余等待时间。
func (a *App) hideAll() {
	a.readerDrag.active = false
	a.finishColorPick(a.pickerSession, "", nil, false)
	if a.picker != nil {
		a.picker.Hide()
	}
	a.visible = false
	a.stopAuto(true)
	a.main.Hide()
	a.strip.Hide()
}

// boss 实现老板键：任一相关窗口可见时全部隐藏，否则优先恢复阅读会话。
func (a *App) boss() {
	if a.visible || a.main.IsVisible() || a.pickerSession != nil {
		a.hideAll()
		return
	}
	if a.engine == nil {
		a.startReading(a.resumeBook(), -1)
	} else {
		a.visible = true
		a.strip.ShowInactive()
		a.scheduleAuto()
	}
}
func (a *App) resumeBook() string {
	if a.book(a.settings.CurrentBookID) != nil {
		return a.settings.CurrentBookID
	}
	if a.selectedBook() != nil {
		return a.selected
	}
	if len(a.books) > 0 {
		return a.books[0].ID
	}
	return ""
}

// startReading 打开指定书籍；offset 为负时继续已保存位置，否则从给定字节偏移定位。
// 重建排版后只显示阅读条，不获取键盘焦点，并按用户配置决定是否收起书架。
func (a *App) startReading(id string, offset int) {
	book := a.book(id)
	if book == nil {
		a.notify(a.T("请先导入书籍"))
		a.showMain()
		return
	}
	text, err := a.store.ReadText(id)
	if err != nil {
		a.fail(err)
		return
	}
	a.stopAuto(false)
	a.engine = reader.NewWithOptions(text, a.settings.CharactersPerLine, a.settings.Lines, reader.Options{ParagraphPaging: a.settings.ParagraphPaging})
	a.active = id
	a.settings.CurrentBookID = id
	if offset < 0 {
		offset = book.Position
	}
	a.pageIndex = a.engine.FindPage(offset)
	a.visible = true
	a.modalOpen = false
	a.recordPosition(book.Finished && offset >= len(text))
	a.resizeReader()
	a.strip.SetAlwaysOnTop(a.settings.Topmost)
	a.strip.ShowInactive()
	if a.settings.AutoHideMain {
		a.main.Hide()
	}
	a.scheduleAuto()
	a.saveSettings()
	a.invalidate()
}
func (a *App) resizeReader() {
	if a.strip == nil {
		return
	}
	width := int(float64(a.settings.CharactersPerLine)*a.settings.FontSize + 24)
	display := mygo.Screen.PrimaryDisplay()
	width = min(width, display.WorkArea.Width-24)
	height := int(a.settings.FontSize*1.8*float64(a.settings.Lines)) + 46
	a.strip.SetSize(max(100, width), height)
}

// recordPosition 保存当前段起点；读完时保存正文总长度，使进度明确达到 100%。
func (a *App) recordPosition(finished bool) {
	if a.engine == nil || a.active == "" {
		return
	}
	position := a.engine.Pages[a.pageIndex].Start
	if finished {
		position = len(a.engine.Text)
	}
	err := a.store.Update(a.active, func(book *library.Book) {
		book.Position = position
		book.Finished = finished
		book.LastReadAt = time.Now()
	})
	if err != nil {
		a.fail(err)
	}
	delete(a.excerpts, a.active)
	a.refresh()
}

// turn 按段翻页；隐藏期间忽略操作，越过最后一段后标记读完并停止自动阅读。
func (a *App) turn(delta int) {
	if !a.visible || a.engine == nil {
		return
	}
	a.stopAuto(false)
	next := a.pageIndex + delta
	if next >= len(a.engine.Pages) {
		a.recordPosition(true)
		a.settings.AutoRead = false
		a.saveSettings()
		a.invalidate()
		return
	}
	a.pageIndex = max(0, next)
	a.recordPosition(false)
	a.scheduleAuto()
	a.invalidate()
}

// reflow 使用旧段起点定位新排版中的对应段，而不是沿用可能已经失效的段号。
func (a *App) reflow() {
	if a.engine == nil {
		return
	}
	offset := a.engine.Pages[a.pageIndex].Start
	a.engine = reader.NewWithOptions(a.engine.Text, a.settings.CharactersPerLine, a.settings.Lines, reader.Options{ParagraphPaging: a.settings.ParagraphPaging})
	a.pageIndex = a.engine.FindPage(offset)
	a.resizeReader()
	a.stopAuto(false)
	a.scheduleAuto()
	a.invalidate()
}

// stopAuto 取消当前等待；preserve 为真时记录剩余时间，供隐藏后恢复使用。
func (a *App) stopAuto(preserve bool) {
	// Stop 无法撤回已经排入主线程队列的回调，代数变化会让这些旧回调失效。
	a.autoGeneration++
	if a.autoTimer != nil {
		a.autoTimer.Stop()
		a.autoTimer = nil
	}
	if preserve && !a.autoDue.IsZero() {
		a.autoRemaining = max(time.Millisecond, time.Until(a.autoDue))
	} else {
		a.autoRemaining = 0
	}
	a.autoDue = time.Time{}
}

// scheduleAuto 仅为可见且开启自动阅读的会话安排下一次翻页。
func (a *App) scheduleAuto() {
	if !a.settings.AutoRead || !a.visible || a.engine == nil {
		return
	}
	delay := a.autoRemaining
	if delay <= 0 {
		delay = a.engine.Pages[a.pageIndex].Delay(a.settings.AutoSpeed)
	}
	a.autoRemaining = 0
	a.autoDue = time.Now().Add(delay)
	generation := a.autoGeneration
	a.autoTimer = time.AfterFunc(delay, func() {
		a.main.Update(func() {
			if generation == a.autoGeneration && a.visible && a.settings.AutoRead {
				a.turn(1)
			}
		})
	})
}
func (a *App) toggleAuto() {
	a.settings.AutoRead = !a.settings.AutoRead
	a.stopAuto(false)
	a.scheduleAuto()
	a.saveSettings()
	a.invalidate()
}

func (a *App) rebuildTray() {
	menu := mygo.NewMenu([]*mygo.MenuItem{{Label: a.T("打开书架"), Click: func(*mygo.MenuItem, *mygo.Window) { a.showMain() }}, {Label: a.T("继续阅读"), Click: func(*mygo.MenuItem, *mygo.Window) { a.startReading(a.resumeBook(), -1) }}, {Label: a.T("一键隐藏"), Click: func(*mygo.MenuItem, *mygo.Window) { a.hideAll() }}, {Label: a.T("阅读设置"), Click: func(*mygo.MenuItem, *mygo.Window) { a.page = "settings"; a.showMain() }}, {Type: mygo.MenuItemSeparator}, {Label: a.T("退出拾页"), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }}})
	if a.tray != nil {
		a.tray.SetMenu(menu)
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: "Leafhush", Icon: assets.TrayIcon, ToolTip: "Leafhush · 拾页", Menu: menu})
	if err != nil {
		a.fail(err)
		a.main.Show()
		return
	}
	a.tray = tray
}
func (a *App) chooseFiles(folder bool) {
	title := a.T("导入书籍")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.main, Title: title, Directory: folder, Multiple: !folder, Filters: []mygo.FileFilter{{Name: "TXT / EPUB", Extensions: []string{"txt", "epub"}}}})
		a.main.Update(func() {
			if err != nil {
				a.fail(err)
			} else if len(paths) > 0 {
				a.discover(paths)
			}
		})
	}()
}

// discover 在后台扫描批量导入路径，随后在主线程展示待导入清单。
func (a *App) discover(paths []string) {
	if a.importing {
		return
	}
	a.importing = true
	a.importErrors = nil
	a.importDone = 0
	a.importReady = nil
	a.importCurrent = a.T("正在扫描文件夹…")
	a.openModal("import")
	ctx, cancel := context.WithCancel(context.Background())
	a.importCancel = cancel
	go func() {
		found, errs := library.Discover(ctx, paths)
		a.main.Update(func() {
			a.importing = false
			a.importReady = found
			a.importCurrent = ""
			for _, err := range errs {
				a.importErrors = append(a.importErrors, err.Error())
			}
			if len(found) == 0 {
				a.importCurrent = a.T("没有找到可导入的书籍")
			}
			a.invalidate()
		})
	}()
}

// importBooks 顺序解析待导入文件并累计逐项结果；单本失败不影响后续文件。
// 取消在文件之间检查，已经成功写入的书籍会保留。
func (a *App) importBooks() {
	if a.importing || len(a.importReady) == 0 {
		return
	}
	paths := append([]string(nil), a.importReady...)
	a.importing = true
	a.importDone = 0
	a.importAdded = 0
	a.importSkipped = 0
	a.importErrors = nil
	ctx, cancel := context.WithCancel(context.Background())
	a.importCancel = cancel
	go func() {
		for i, path := range paths {
			if ctx.Err() != nil {
				break
			}
			book, err := library.Import(path)
			added := false
			if err == nil {
				_, added, err = a.store.Add(book)
			}
			i, name, added, err := i, filepath.Base(path), added, err
			a.main.Update(func() {
				a.importDone = i + 1
				a.importCurrent = name
				if err != nil {
					a.importErrors = append(a.importErrors, name+": "+err.Error())
				} else if added {
					a.importAdded++
				} else {
					a.importSkipped++
				}
				a.invalidate()
			})
		}
		a.main.Update(func() {
			a.importing = false
			a.importReady = nil
			a.importCurrent = a.T("导入完成")
			a.refresh()
			a.invalidate()
		})
	}()
}
func (a *App) openSearch(id string) {
	a.selected = id
	a.query = ""
	a.searchHits = nil
	a.searchEngine = nil
	a.searchPerformed = false
	a.searchGeneration++
	text, err := a.store.ReadText(id)
	if err != nil {
		a.fail(err)
		return
	}
	// Search 只使用 Engine.Text，无需为定位弹窗执行完整分页排版。
	a.searchEngine = &reader.Engine{Text: text}
	a.openModal("locate")
}

// search 在后台搜索当前书籍；使用代数丢弃被新查询替代的旧结果。
func (a *App) search() {
	if a.searchEngine == nil {
		return
	}
	a.searchGeneration++
	generation := a.searchGeneration
	engine, query := a.searchEngine, a.query
	go func() {
		hits := engine.Search(query, 200)
		a.main.Update(func() {
			if generation == a.searchGeneration {
				a.searchHits = hits
				a.searchPerformed = true
				a.invalidate()
			}
		})
	}()
}
func (a *App) editBook(id string) {
	a.selected = id
	if book := a.selectedBook(); book != nil {
		a.editTitle = book.Title
		a.editAuthor = book.Author
		a.editCover = ""
		a.editPreview = nil
		a.editClearCover = false
		a.openModal("edit")
	}
}
func (a *App) saveBook() {
	if strings.TrimSpace(a.editTitle) == "" {
		a.notify(a.T("请填写书籍名称。"))
		return
	}
	id := a.selected
	if a.editCover != "" {
		if err := a.store.SetCover(id, a.editCover); err != nil {
			a.fail(err)
			return
		}
	} else if a.editClearCover {
		if err := a.store.ClearCover(id); err != nil {
			a.fail(err)
			return
		}
	}
	if err := a.store.Update(id, func(book *library.Book) {
		book.Title = strings.TrimSpace(a.editTitle)
		book.Author = strings.TrimSpace(a.editAuthor)
	}); err != nil {
		a.fail(err)
		return
	}
	delete(a.coverImages, id)
	a.refresh()
	a.modalOpen = false
	a.notify(a.T("书籍信息已更新"))
}

// chooseCover 在后台选择并验证图片，切回主线程后更新编辑草稿和封面预览。
func (a *App) chooseCover() {
	title := a.T("更换封面")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.main, Title: title, Filters: []mygo.FileFilter{{Name: "Images", Extensions: []string{"png", "jpg", "jpeg", "gif"}}}})
		var preview ui.ImageSource
		if err == nil && len(paths) > 0 {
			var data []byte
			data, err = library.LoadCover(paths[0])
			if err == nil {
				preview, err = ui.DecodeImage(data)
			}
		}
		a.main.Update(func() {
			if err != nil {
				a.fail(err)
			} else if len(paths) > 0 {
				a.editCover = paths[0]
				a.editPreview = preview
				a.editClearCover = false
			}
			a.invalidate()
		})
	}()
}

// reveal 优先定位原始文件；原文件已失效时退回书架托管副本的位置。
func (a *App) reveal(id string) {
	book := a.book(id)
	if book == nil {
		return
	}
	path := book.SourcePath
	if _, err := os.Stat(path); err != nil {
		path = a.store.TextPath(id)
		a.notify(a.T("原文件不可用，已打开书架副本位置"))
	}
	go mygo.Shell.ShowItemInFolder(path)
}

// checkUpdates 合并重复的检查请求，在后台访问 GitHub 并在主线程更新版本状态。
func (a *App) checkUpdates() {
	if a.updateBusy {
		return
	}
	a.updateBusy = true
	a.updateError = ""
	ctx, cancel := context.WithCancel(context.Background())
	a.checkCancel = cancel
	go func() {
		result, err := update.NewClient().Check(ctx, update.Version)
		a.main.Update(func() {
			a.updateBusy = false
			a.updateResult = result
			if err != nil {
				a.updateError = err.Error()
			}
			a.invalidate()
		})
	}()
}
func (a *App) handleBookAction(id, key string) {
	a.selected = id
	switch key {
	case "read":
		a.startReading(id, -1)
	case "locate":
		a.openSearch(id)
	case "edit":
		a.editBook(id)
	case "reveal":
		a.reveal(id)
	case "remove":
		a.openModal("remove")
	}
}
func (a *App) openProject(url string) {
	go func() {
		if err := mygo.Shell.OpenExternal(url); err != nil {
			a.main.Update(func() { a.fail(err) })
		}
	}()
}

// ImportArguments 接收第二个实例转发的路径；窗口未创建时暂存，Ready 后统一导入。
// 不带路径时尊重启动隐藏设置，带路径时展示书架供用户确认导入。
func (a *App) ImportArguments(paths []string) {
	if a.main == nil {
		a.readyPaths = append(a.readyPaths, paths...)
		return
	}
	a.main.Update(func() {
		if !a.settings.StartHidden || len(paths) > 0 {
			a.showMain()
		}
		if len(paths) > 0 {
			a.discover(paths)
		}
	})
}
func (a *App) debugString() string {
	return fmt.Sprintf("books=%d reading=%s visible=%t", len(a.books), a.active, a.visible)
}

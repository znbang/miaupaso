package main

import (
	_ "embed"
	"log"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.png
var trayIcon []byte

type app struct {
	manager     *serviceManager
	window      *mygo.Window
	tray        *mygo.Tray
	menuItems   map[serviceID]*mygo.MenuItem
	trayError   string
	quitting    atomic.Bool
	showOnReady bool
}

func (a *app) view(c *ui.Context) {
	theme := c.Theme()
	ui.Scroll(c).Fill().Background(theme.Background).Children(func() {
		ui.Column(c).FillWidth().Gap(16).Padding(28).Children(func() {
			a.serviceView(c, socksService, "SOCKS5 代理 (home)", "監聽位址：:1080")
			a.serviceView(c, socksBentoService, "SOCKS5 代理 (bento)", "監聽位址：:1081")
			a.serviceView(c, exitNodeService, "Tailcat Exit Node", "使用 default 伺服器金鑰")

			if a.trayError != "" {
				ui.Text(c, "系統匣無法啟動："+a.trayError).TextColor(theme.TextMuted)
			}
			ui.Text(c, "關閉視窗後可從系統匣繼續管理。").FontSize(12).TextColor(theme.TextMuted)
		})
	})
}

func (a *app) serviceView(c *ui.Context, id serviceID, title, description string) {
	state := a.manager.snapshot(id)
	theme := c.Theme()
	ui.Row(c.Key(id)).FillWidth().Padding(18).Radius(12).Border(1, theme.Border).Background(theme.Surface).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(16).Bold()
				color := theme.TextMuted
				if state.phase == phaseRunning {
					color = theme.Accent
				}
				if state.phase == phaseFailed {
					color = theme.Warning
				}
				ui.Text(c, state.label()).FontSize(12).Bold().TextColor(color)
			})
			ui.Text(c, description).FontSize(13).TextColor(theme.TextMuted).Wrap()
			if state.err != "" {
				ui.Text(c, state.err).FontSize(12).TextColor(theme.TextMuted).Wrap()
			}
			if state.phase == phaseRunning && state.address != "" {
				address := string(state.address)
				ui.TextInput(c.Key(string(id)+"-address"), &address).FillWidth().ReadOnly(true).Label("Key")
				if ui.Button(c, "複製連線位址").Clicked() {
					c.WriteClipboard(string(state.address))
				}
			}
		})
		enabled := state.active()
		if ui.Switch(c.Key(string(id)+"-switch"), &enabled).Label(title).Clicked() {
			if enabled {
				a.manager.start(id)
			} else {
				a.manager.stop(id)
			}
		}
	})
}

func (a *app) requestRefresh() {
	if a.quitting.Load() || a.window == nil {
		return
	}
	a.window.Update(func() { a.syncTrayMenu() })
}

func (a *app) syncTrayMenu() {
	for id, item := range a.menuItems {
		state := a.manager.snapshot(id)
		item.SetChecked(state.active())
		item.SetEnabled(state.phase != phaseStopping)
	}
}

func (a *app) toggleFromMenu(id serviceID, item *mygo.MenuItem) {
	if item.Checked {
		a.manager.start(id)
	} else {
		a.manager.stop(id)
	}
}

func (a *app) showWindow() {
	if a.window == nil {
		a.showOnReady = true
		return
	}
	a.window.Show()
	a.window.Restore()
	a.window.Focus()
}

func main() {
	a := &app{}
	a.manager = newServiceManager(a.requestRefresh)
	mygo.App.SetName("mytailcat")
	mygo.App.SetVersion("0.1.0")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.OnSecondInstance(func([]string, string) {
		a.showWindow()
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.quitting.Store(true)
		a.manager.stopAll()
	})

	mygo.App.WhenReady(func() {
		a.window = mygo.NewWindow(mygo.WindowOptions{
			Title:     "mytailcat",
			Width:     520,
			Height:    420,
			MinWidth:  460,
			MinHeight: 280,
			Content:   ui.View(a.view),
		})
		if a.showOnReady {
			a.showWindow()
			a.showOnReady = false
		}
		a.window.OnClose(func(event *mygo.CloseEvent) {
			if !a.quitting.Load() && a.tray != nil {
				event.PreventDefault()
				a.window.Hide()
			}
		})

		socksItem := &mygo.MenuItem{
			ID:    "socks-home",
			Label: "SOCKS5 代理 (home)",
			Type:  mygo.MenuItemCheckbox,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) { a.toggleFromMenu(socksService, item) },
		}
		socksBentoItem := &mygo.MenuItem{
			ID:    "socks-bento",
			Label: "SOCKS5 代理 (bento)",
			Type:  mygo.MenuItemCheckbox,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) { a.toggleFromMenu(socksBentoService, item) },
		}
		exitNodeItem := &mygo.MenuItem{
			ID:    string(exitNodeService),
			Label: "Tailcat Exit Node",
			Type:  mygo.MenuItemCheckbox,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) { a.toggleFromMenu(exitNodeService, item) },
		}
		a.menuItems = map[serviceID]*mygo.MenuItem{
			socksService:      socksItem,
			socksBentoService: socksBentoItem,
			exitNodeService:   exitNodeItem,
		}
		menu := mygo.NewMenu([]*mygo.MenuItem{
			socksItem,
			socksBentoItem,
			exitNodeItem,
			mygo.Separator(),
			{Label: "開啟管理視窗", Click: func(*mygo.MenuItem, *mygo.Window) {
				a.showWindow()
			}},
			mygo.Separator(),
			{Role: mygo.RoleQuit, Label: "結束程式"},
		})
		var err error
		a.tray, err = mygo.NewTray(mygo.TrayOptions{
			ID:      "mytailcat-tray",
			Icon:    trayIcon,
			ToolTip: "mytailcat",
			Menu:    menu,
		})
		if err != nil {
			a.trayError = err.Error()
			log.Printf("create system tray: %v", err)
			a.window.Update(func() {})
		} else {
			registerTrayActivation(a.tray, a.showWindow)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

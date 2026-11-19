package main

import (
	"context"
	_ "embed"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"mytailcat/locales"
)

//go:embed assets/Icon.png
var trayIcon []byte

func main() { nsgo.Run(runApp, nsgo.WindowSize(520, 460)) }

func runApp(app *core.Scope) {
	desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
	desktop.SetWindowConstraints(app, desktop.WindowConstraints{MinWidth: 460, MinHeight: 280})
	refresh := core.NewSignal(app, 0)
	manager := newServiceManager(func() {
		app.Post(func() { refresh.Update(func(n int) int { return n + 1 }) })
	})
	nsgo.SetMainView(app, func(cx *core.Scope) core.Node { return appView(cx, manager, refresh) })
	window := desktop.MainWindow(app)
	window.OnClosing(app, func(event *core.WindowClosing) {
		event.Cancel()
		window.Hide()
	})
	desktop.OnReopen(app, window.Show)
	var cancelTrayClick func() bool
	desktop.NewTray(app, desktop.TrayOptions{
		Tooltip: "mytailcat",
		Icon:    trayIcon,
		OnClick: func() {
			if cancelTrayClick != nil && cancelTrayClick() {
				cancelTrayClick = nil
				window.Focus()
				return
			}
			cancelTrayClick = app.AfterFunc(500*time.Millisecond, func() { cancelTrayClick = nil })
		},
		Menu: func() []desktop.MenuItem {
			return []desktop.MenuItem{
				{Label: locales.SocksHome(app), Checkable: true, Checked: manager.snapshot(socksService).active(), OnSelect: func() { toggleService(manager, socksService) }},
				{Label: locales.SocksBento(app), Checkable: true, Checked: manager.snapshot(socksBentoService).active(), OnSelect: func() { toggleService(manager, socksBentoService) }},
				{Label: locales.ExitNode(app), Checkable: true, Checked: manager.snapshot(exitNodeService).active(), OnSelect: func() { toggleService(manager, exitNodeService) }},
				{Separator: true},
				{Label: locales.OpenWindow(app), OnSelect: window.Show},
				{Label: locales.Quit(app), Role: core.MenuQuit},
			}
		},
	})
	app.OnQuit(func(context.Context) { manager.stopAll() })
}

func toggleService(manager *serviceManager, id serviceID) {
	if manager.snapshot(id).active() {
		manager.stop(id)
	} else {
		manager.start(id)
	}
}

func appView(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int]) core.Node {
	return core.Scroll{Class: "flex-1", Children: []core.Node{core.View{Class: "flex-1 p-7 gap-4 bg-white dark:bg-neutral-950", Children: []core.Node{
		serviceCard(cx, manager, refresh, socksService, locales.SocksHome(cx), locales.HomeListen(cx)),
		serviceCard(cx, manager, refresh, socksBentoService, locales.SocksBento(cx), locales.BentoListen(cx)),
		serviceCard(cx, manager, refresh, exitNodeService, locales.ExitNode(cx), locales.DefaultKey(cx)),
		core.Text{Class: "text-xs text-neutral-500 dark:text-neutral-400", Content: locales.CloseHint(cx)},
	}}}}
}

func serviceCard(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], id serviceID, title, description string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		refresh.Get()
		return serviceCardView(cx, manager, id, title, description, refresh)
	})
}

func serviceCardView(cx *core.Scope, manager *serviceManager, id serviceID, title, description string, refresh *core.Signal[int]) core.Node {
	state := manager.snapshot(id)
	label := statusLabel(cx, state.phase)
	statusColor := "text-neutral-500"
	if state.phase == phaseRunning {
		statusColor = "text-green-600"
	} else if state.phase == phaseFailed {
		statusColor = "text-red-600"
	}
	children := []core.Node{
		core.View{Class: "flex-row items-center gap-4", Children: []core.Node{
			core.Text{Class: "min-w-0 flex-1 text-base font-semibold text-neutral-900 dark:text-white", Content: title},
			core.View{Class: "flex-row items-center gap-3", Children: []core.Node{
				core.Text{Class: statusColor + " text-xs font-semibold", Content: label},
				ui.Switch{Checked: func() bool { return manager.snapshot(id).active() },
					Disabled: func() bool { return manager.snapshot(id).phase == phaseStopping },
					OnChange: func(on bool) {
						if on {
							manager.start(id)
						} else {
							manager.stop(id)
						}
					}, Label: title},
			}},
		}},
		core.Text{Class: "text-sm text-neutral-500 dark:text-neutral-400", Content: description},
	}
	if state.err != "" {
		children = append(children, core.Text{Class: "text-xs text-red-600", Content: state.err})
	}
	if id == exitNodeService {
		address := string(state.address)
		enabled := state.phase == phaseRunning && address != ""
		children = append(children,
			core.View{Class: "flex-row items-center gap-2", Children: []core.Node{
				ui.Input{Value: func() string { return address }, Readonly: true, Disabled: func() bool { return !enabled }, Class: "min-w-0 flex-1 font-mono text-xs"},
				ui.Button{Text: locales.CopyAddress(cx), Disabled: func() bool { return !enabled }, OnPress: func() {
					if enabled {
						cx.SetClipboard(address)
					}
				}},
			}})
	}
	return core.View{Class: "p-4 gap-3 rounded-xl border border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-900", Children: children}
}

func statusLabel(cx *core.Scope, phase servicePhase) string {
	switch phase {
	case phaseStarting:
		return locales.StatusStarting(cx)
	case phaseRunning:
		return locales.StatusRunning(cx)
	case phaseStopping:
		return locales.StatusStopping(cx)
	case phaseFailed:
		return locales.StatusFailed(cx)
	default:
		return locales.StatusStopped(cx)
	}
}

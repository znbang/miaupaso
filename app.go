package main

import (
	"context"
	_ "embed"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"mytailcat/locales"
)

//go:embed assets/Icon.png
var trayIcon []byte

func main() { nsgo.Run(runApp, nsgo.WindowSize(500, 440)) }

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
	copied := core.NewSignal(cx, false)
	var resetCopy func() bool
	copyAddress := func(address string) {
		cx.SetClipboard(address)
		copied.Set(true)
		if resetCopy != nil {
			resetCopy()
		}
		resetCopy = cx.AfterFunc(1500*time.Millisecond, func() {
			copied.Set(false)
			resetCopy = nil
		})
	}
	return core.Scroll{Class: "flex-1 bg-neutral-50 dark:bg-neutral-950", Children: []core.Node{
		core.View{Class: "flex-1 p-5 gap-4 bg-neutral-50 dark:bg-neutral-950", Children: []core.Node{
			appHeader(cx, manager, refresh),
			core.View{Class: "gap-1.5", Children: []core.Node{
				core.Text{Class: "px-1 text-xs font-semibold text-neutral-500 dark:text-neutral-400", Content: locales.SocksSection(cx)},
				core.View{Class: "rounded-xl border border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-900", Children: []core.Node{
					serviceRow(cx, manager, refresh, socksService, locales.SocksHomeName(cx), locales.HomeListen(cx), lucide.Globe),
					core.View{Class: "mx-4 h-px bg-neutral-100 dark:bg-neutral-800"},
					serviceRow(cx, manager, refresh, socksBentoService, locales.SocksBentoName(cx), locales.BentoListen(cx), lucide.Globe),
				}},
			}},
			exitNodeCard(cx, manager, refresh, copied, copyAddress),
			core.Text{Class: "px-1 text-xs text-neutral-500 dark:text-neutral-400", Content: locales.CloseHint(cx)},
		}},
	}}
}

func appHeader(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		refresh.Get()
		allIDs := []serviceID{socksService, socksBentoService, exitNodeService}
		running := 0
		active := 0
		for _, id := range allIDs {
			s := manager.snapshot(id)
			if s.phase == phaseRunning {
				running++
			}
			if s.active() {
				active++
			}
		}
		actionLabel := locales.StartAll(cx)
		actionVariant := ui.ButtonPrimary
		onAction := func() {
			for _, id := range allIDs {
				manager.start(id)
			}
		}
		if active > 0 {
			actionLabel = locales.StopAll(cx)
			actionVariant = ui.ButtonSecondary
			onAction = func() { manager.stopAll() }
		}
		return core.View{Class: "flex-row items-center gap-3 px-1 pb-1", Children: []core.Node{
			core.Image{Source: core.ImageSource{Data: trayIcon}, Class: "h-9 w-9 rounded-lg"},
			core.View{Class: "min-w-0 flex-1 gap-0.5", Children: []core.Node{
				core.Text{Class: "text-base font-semibold text-neutral-900 dark:text-white", Content: "mytailcat"},
				core.Text{Class: "text-xs text-neutral-500 dark:text-neutral-400", Content: locales.RunningSummary(cx, strconv.Itoa(running), strconv.Itoa(len(allIDs)))},
			}},
			ui.Button{Text: actionLabel, Variant: actionVariant, Size: ui.SizeSmall, OnPress: onAction},
		}}
	})
}

func serviceRow(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], id serviceID, title, description string, iconFn func() *core.SVG) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		refresh.Get()
		return serviceRowView(cx, manager, id, title, description, iconFn)
	})
}

func exitNodeCard(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], copied *core.Signal[bool], onCopy func(string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		refresh.Get()
		state := manager.snapshot(exitNodeService)
		children := []core.Node{
			serviceRowView(cx, manager, exitNodeService, locales.ExitNode(cx), locales.DefaultKey(cx), lucide.Waypoints),
		}
		address := string(state.address)
		enabled := state.phase == phaseRunning && address != ""
		copyText := locales.CopyAddress(cx)
		if copied.Get() {
			copyText = locales.CopiedAddress(cx)
		}
		children = append(children,
			core.View{Class: "mx-4 h-px bg-neutral-100 dark:bg-neutral-800"},
			core.View{Class: "px-4 py-2.5 flex-row items-center gap-2", Children: []core.Node{
				ui.Input{Value: func() string { return address }, Readonly: true, Disabled: func() bool { return !enabled }, Class: "min-w-0 flex-1 font-mono text-xs"},
				ui.Button{Text: copyText, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: func() bool { return !enabled }, OnPress: func() {
					if enabled {
						onCopy(address)
					}
				}},
			}},
		)
		return core.View{Class: "rounded-xl border border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-900", Children: children}
	})
}

func serviceRowView(cx *core.Scope, manager *serviceManager, id serviceID, title, description string, iconFn func() *core.SVG) core.Node {
	state := manager.snapshot(id)
	label, badgeVariant := statusBadge(cx, state.phase)
	statusNodes := []core.Node{}
	if state.phase == phaseStarting || state.phase == phaseStopping {
		statusNodes = append(statusNodes, ui.Spinner{Size: 12, LineWidth: 1.5, Label: label})
	}
	statusNodes = append(statusNodes, ui.Badge{Text: label, Variant: badgeVariant})
	children := []core.Node{
		core.View{Class: "flex-row items-center gap-3", Children: []core.Node{
			core.View{Class: "h-8 w-8 items-center justify-center rounded-lg bg-neutral-100 dark:bg-neutral-800", Children: []core.Node{
				core.Icon{SVG: iconFn(), Class: "size-4 text-neutral-600 dark:text-neutral-300"},
			}},
			core.View{Class: "min-w-0 flex-1 gap-0.5", Children: []core.Node{
				core.Text{Class: "text-sm font-semibold text-neutral-900 dark:text-white", Content: title},
				core.Text{Class: "text-xs text-neutral-500 dark:text-neutral-400", Content: description},
			}},
			core.View{Class: "flex-row items-center gap-2.5", Children: append(statusNodes,
				ui.Switch{Checked: func() bool { return manager.snapshot(id).active() },
					Disabled: func() bool { return manager.snapshot(id).phase == phaseStopping },
					OnChange: func(on bool) {
						if on {
							manager.start(id)
						} else {
							manager.stop(id)
						}
					}, Label: title},
			)},
		}},
	}
	if state.err != "" {
		children = append(children, core.View{Class: "rounded-lg bg-red-50 px-3 py-2 dark:bg-red-950/50", Children: []core.Node{
			core.Text{Class: "text-xs text-red-700 dark:text-red-300", Content: state.err},
		}})
	}
	return core.View{Class: "px-4 py-3.5 gap-2", Children: children}
}

func statusBadge(cx *core.Scope, phase servicePhase) (string, ui.BadgeVariant) {
	switch phase {
	case phaseStarting:
		return locales.StatusStarting(cx), ui.BadgeWarn
	case phaseRunning:
		return locales.StatusRunning(cx), ui.BadgeSuccess
	case phaseStopping:
		return locales.StatusStopping(cx), ui.BadgeWarn
	case phaseFailed:
		return locales.StatusFailed(cx), ui.BadgeDanger
	default:
		return locales.StatusStopped(cx), ui.BadgeNeutral
	}
}

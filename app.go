package main

import (
	"context"
	_ "embed"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/znbang/miaupaso/locales"
)

//go:embed assets/Icon.png
var trayIcon []byte

func main() { nsgo.Run(runApp, nsgo.WindowSize(520, 480)) }

func runApp(app *core.Scope) {
	desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
	desktop.SetWindowConstraints(app, desktop.WindowConstraints{MinWidth: 460, MinHeight: 360})
	refresh := core.NewSignal(app, 0)
	launchAtLogin := core.NewSignal(app, false)
	refreshLaunchAtLogin := func() {
		desktop.LaunchAtLogin(app, func(on bool) {
			app.Post(func() { launchAtLogin.Set(on) })
		})
	}
	refreshLaunchAtLogin()
	setLaunchAtLogin := func(on bool) {
		launchAtLogin.Set(on)
		desktop.SetLaunchAtLogin(app, on)
		refreshLaunchAtLogin()
	}
	manager := newServiceManager(app.DataDir(), func() {
		app.Post(func() { refresh.Update(func(n int) int { return n + 1 }) })
	})
	nsgo.SetMainView(app, func(cx *core.Scope) core.Node {
		return appView(cx, manager, refresh, launchAtLogin, setLaunchAtLogin)
	})
	window := desktop.MainWindow(app)
	window.OnClosing(app, func(event *core.WindowClosing) {
		event.Cancel()
		window.Hide()
	})
	if desktop.LaunchedAtLogin(app) {
		window.Hide()
	}
	desktop.OnReopen(app, window.Show)
	desktop.NewTray(app, desktop.TrayOptions{
		Tooltip: "miaupaso",
		Icon:    trayIcon,
		OnClick: window.Focus,
		Menu: func() []desktop.MenuItem {
			items := []desktop.MenuItem{
				{Label: locales.ExitNode(app), Checkable: true, Checked: manager.snapshot(exitNodeService).active(), OnSelect: func() { toggleService(manager, exitNodeService) }},
			}
			for _, proxy := range manager.socksList() {
				sid := socksServiceID(proxy.ID)
				items = append(items, desktop.MenuItem{
					Label:     proxy.Name + " (" + proxy.ListenAddr + ")",
					Checkable: true,
					Checked:   manager.snapshot(sid).active(),
					OnSelect:  func() { toggleService(manager, sid) },
				})
			}
			items = append(items,
				desktop.MenuItem{Separator: true},
				desktop.MenuItem{Label: locales.OpenWindow(app), OnSelect: window.Show},
				desktop.MenuItem{Label: locales.Quit(app), Role: core.MenuQuit},
			)
			return items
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

func appView(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], launchAtLogin *core.Signal[bool], setLaunchAtLogin func(bool)) core.Node {
	copied := core.NewSignal(cx, false)
	var resetCopy func() bool
	copyAddress := func(address string) {
		cx.SetClipboard(address)
		copied.Set(true)
		if resetCopy != nil {
			resetCopy()
		}
		resetCopy = cx.AfterFunc(220*time.Millisecond, func() {
			copied.Set(false)
			resetCopy = nil
		})
	}

	dialogOpen := core.NewSignal(cx, false)
	editingID := core.NewSignal(cx, "")
	formName := core.NewSignal(cx, "")
	formListenHost := core.NewSignal(cx, "localhost")
	formListenPort := core.NewSignal(cx, "")
	formTarget := core.NewSignal(cx, "")
	formErr := core.NewSignal(cx, "")
	socksErr := core.NewSignal(cx, "")

	openAdd := func() {
		editingID.Set("")
		formName.Set("")
		formListenHost.Set("localhost")
		formListenPort.Set(findAvailableSocksPort(manager.socksList(), 1080))
		formTarget.Set("")
		formErr.Set("")
		socksErr.Set("")
		dialogOpen.Set(true)
	}
	openEdit := func(proxy socksProxyConfig) {
		hostMode, port := splitListenAddr(proxy.ListenAddr)
		editingID.Set(proxy.ID)
		formName.Set(proxy.Name)
		formListenHost.Set(hostMode)
		formListenPort.Set(port)
		formTarget.Set(proxy.TargetAddr)
		formErr.Set("")
		socksErr.Set("")
		dialogOpen.Set(true)
	}
	saveProxy := func() {
		listenAddr, err := buildListenAddr(formListenHost.Get(), formListenPort.Get())
		if err != nil {
			formErr.Set(err.Error())
			return
		}
		id := editingID.Get()
		if id == "" {
			_, err = manager.addSocks(formName.Get(), listenAddr, formTarget.Get())
		} else {
			err = manager.updateSocks(id, formName.Get(), listenAddr, formTarget.Get())
		}
		if err != nil {
			formErr.Set(err.Error())
			return
		}
		formErr.Set("")
		socksErr.Set("")
		dialogOpen.Set(false)
	}

	deleteOpen := core.NewSignal(cx, false)
	deleteTarget := core.NewSignal(cx, socksProxyConfig{})
	openDelete := func(proxy socksProxyConfig) {
		socksErr.Set("")
		deleteTarget.Set(proxy)
		deleteOpen.Set(true)
	}

	return core.View{Class: "flex-1 bg-neutral-50 dark:bg-neutral-950", Children: []core.Node{
		core.View{Class: "flex-1 p-5 gap-4 bg-neutral-50 dark:bg-neutral-950", Children: []core.Node{
			exitNodeCard(cx, manager, refresh, copied, copyAddress),
			socksSection(cx, manager, refresh, socksErr, openAdd, openEdit, openDelete),
			core.View{Class: "flex-row items-center justify-between gap-3 px-1", Children: []core.Node{
				core.View{Class: "flex-row items-center gap-2", Children: []core.Node{
					ui.Switch{Checked: launchAtLogin.Get, OnChange: setLaunchAtLogin, Label: locales.LaunchAtLogin(cx)},
					core.Text{Class: "text-xs text-neutral-700 dark:text-neutral-300", Content: locales.LaunchAtLogin(cx)},
				}},
				ui.Button{Text: locales.OpenConfigDir(cx), Icon: lucide.FolderOpen, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { _ = openConfigDir(cx.DataDir()) }},
			}},
		}},
		socksProxyDialog(cx, dialogOpen, editingID, formName, formListenHost, formListenPort, formTarget, formErr, saveProxy),
		deleteProxyAlert(cx, manager, deleteOpen, deleteTarget, socksErr),
	}}
}

func socksSection(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], socksErr *core.Signal[string], openAdd func(), openEdit, openDelete func(socksProxyConfig)) core.Node {
	return core.View{Class: "flex-1 min-h-0 gap-1.5", Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			refresh.Get()
			socksIDs := manager.socksIDs()
			anyActive := false
			for _, id := range socksIDs {
				if manager.snapshot(id).active() {
					anyActive = true
					break
				}
			}
			actionLabel := locales.StartAll(cx)
			actionVariant := ui.ButtonPrimary
			onAction := func() {
				for _, id := range socksIDs {
					manager.start(id)
				}
			}
			if anyActive {
				actionLabel = locales.StopAll(cx)
				actionVariant = ui.ButtonSecondary
				onAction = func() {
					for _, id := range socksIDs {
						manager.stop(id)
					}
				}
			}
			return core.View{Class: "flex-row items-center justify-between px-1", Children: []core.Node{
				core.Text{Class: "text-xs font-semibold text-neutral-500 dark:text-neutral-400", Content: locales.SocksSection(cx)},
				core.View{Class: "flex-row items-center gap-2", Children: []core.Node{
					ui.Button{Text: locales.AddProxy(cx), Icon: lucide.Plus, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: openAdd},
					ui.Button{Text: actionLabel, Variant: actionVariant, Size: ui.SizeSmall, Disabled: func() bool { return len(socksIDs) == 0 }, OnPress: onAction},
				}},
			}}
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if msg := manager.configError(); msg != "" {
				return errorBanner(msg)
			}
			if msg := socksErr.Get(); msg != "" {
				return errorBanner(msg)
			}
			return nil
		}),
		core.View{Class: "flex-1 min-h-0 overflow-hidden rounded-xl border border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-900", Children: []core.Node{
			core.Scroll{Class: "flex-1", Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					refresh.Get()
					proxies := manager.socksList()
					if len(proxies) == 0 {
						return core.View{Class: "px-4 py-6 items-center", Children: []core.Node{
							core.Text{Class: "text-xs text-neutral-500 dark:text-neutral-400", Content: locales.EmptyProxiesHint(cx)},
						}}
					}
					rows := make([]core.Node, 0, len(proxies)*2)
					for i, proxy := range proxies {
						if i > 0 {
							rows = append(rows, core.View{Class: "mx-4 h-px bg-neutral-100 dark:bg-neutral-800"})
						}
						rows = append(rows, socksProxyRow(cx, manager, proxy, openEdit, openDelete))
					}
					return core.View{Children: rows}
				}),
			}},
		}},
	}}
}

func socksProxyRow(cx *core.Scope, manager *serviceManager, proxy socksProxyConfig, openEdit, openDelete func(socksProxyConfig)) core.Node {
	sid := socksServiceID(proxy.ID)
	busy := func() bool {
		s := manager.snapshot(sid)
		return s.active() || s.phase == phaseStopping
	}
	return serviceRowView(cx, manager, sid, proxy.Name, proxy.ListenAddr, lucide.Globe,
		ui.Button{
			Icon:     lucide.Pencil,
			Label:    locales.EditProxy(cx),
			Variant:  ui.ButtonGhost,
			Size:     ui.SizeSmall,
			Disabled: busy,
			OnPress:  func() { openEdit(proxy) },
		},
		ui.Button{
			Icon:     lucide.Trash,
			Label:    locales.DeleteProxy(cx),
			Variant:  ui.ButtonGhost,
			Size:     ui.SizeSmall,
			Disabled: busy,
			OnPress:  func() { openDelete(proxy) },
		},
	)
}

func socksProxyDialog(
	cx *core.Scope,
	dialogOpen *core.Signal[bool],
	editingID, formName, formListenHost, formListenPort, formTarget, formErr *core.Signal[string],
	saveProxy func(),
) core.Node {
	return ui.Dialog{
		Open: dialogOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			dialogOpen.Set(open)
		},
		OnConfirm: saveProxy,
		TitleFunc: func() string {
			if editingID.Get() == "" {
				return locales.NewProxy(cx)
			}
			return locales.EditProxy(cx)
		},
		Children: []core.Node{
			core.View{Class: "gap-3", Children: []core.Node{
				dialogField(locales.ProxyName(cx), ui.Input{
					Value:       formName.Get,
					OnChange:    formName.Set,
					Placeholder: locales.ProxyNamePlaceholder(cx),
				}),
				core.View{Class: "flex-row gap-3", Children: []core.Node{
					core.View{Class: "min-w-0 flex-[2]", Children: []core.Node{
						dialogField(locales.ListenAddr(cx), ui.Select[string]{
							OptionsFunc: func() []ui.Option[string] {
								return listenHostOptions(formListenHost.Get())
							},
							Value:    formListenHost.Get,
							OnChange: formListenHost.Set,
							Style:    core.Style{Width: core.Pct(100)},
						}),
					}},
					core.View{Class: "min-w-0 flex-1", Children: []core.Node{
						dialogField(locales.ListenPort(cx), ui.Input{
							Value: formListenPort.Get,
							OnChange: func(v string) {
								formListenPort.Set(digitsOnly(v))
							},
							Placeholder: locales.ListenPortPlaceholder(cx),
							Class:       "font-mono text-xs",
						}),
					}},
				}},
				dialogField(locales.TcAddrLabel(cx), ui.Input{
					Value:       formTarget.Get,
					OnChange:    formTarget.Set,
					Placeholder: locales.TcAddrPlaceholder(cx),
					Class:       "font-mono text-xs",
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					if msg := formErr.Get(); msg != "" {
						return errorBanner(msg)
					}
					return nil
				}),
			}},
		},
		Footer: []core.Node{
			ui.Button{Text: locales.Cancel(cx), Variant: ui.ButtonSecondary, OnPress: func() { dialogOpen.Set(false) }},
			ui.Button{Text: locales.Save(cx), Variant: ui.ButtonPrimary, OnPress: saveProxy},
		},
	}
}

func listenHostOptions(current string) []ui.Option[string] {
	options := []ui.Option[string]{
		{Value: "localhost", Label: "localhost"},
		{Value: "any", Label: "any"},
	}
	seen := map[string]bool{"": true, "localhost": true, "any": true}
	for _, ip := range localListenIPs() {
		if seen[ip] {
			continue
		}
		seen[ip] = true
		options = append(options, ui.Option[string]{Value: ip, Label: ip})
	}
	if !seen[current] {
		options = append(options, ui.Option[string]{Value: current, Label: current})
	}
	return options
}

func digitsOnly(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

func deleteProxyAlert(cx *core.Scope, manager *serviceManager, deleteOpen *core.Signal[bool], deleteTarget *core.Signal[socksProxyConfig], socksErr *core.Signal[string]) core.Node {
	return ui.AlertDialog{
		Open: deleteOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			deleteOpen.Set(open)
		},
		Title: locales.DeleteProxyTitle(cx),
		DescriptionFunc: func() string {
			target := deleteTarget.Get()
			return locales.DeleteProxyConfirm(cx, target.Name, target.ListenAddr)
		},
		Actions: []ui.AlertAction{
			{
				Text:    locales.Cancel(cx),
				Variant: ui.ButtonSecondary,
				Role:    core.AlertCancel,
				OnPress: func() { deleteOpen.Set(false) },
			},
			{
				Text:    locales.DeleteProxy(cx),
				Variant: ui.ButtonPrimary,
				Role:    core.AlertDestructive,
				Color:   ui.ColorsOf(cx).Danger,
				OnPress: func() {
					if err := manager.deleteSocks(deleteTarget.Get().ID); err != nil {
						socksErr.Set(err.Error())
					} else {
						socksErr.Set("")
					}
					deleteOpen.Set(false)
				},
			},
		},
	}
}

func dialogField(label string, control core.Node) core.Node {
	return core.View{Class: "gap-1.5", Children: []core.Node{
		core.Text{Class: "text-xs font-medium text-neutral-700 dark:text-neutral-300", Content: label},
		control,
	}}
}

func exitNodeCard(cx *core.Scope, manager *serviceManager, refresh *core.Signal[int], copied *core.Signal[bool], onCopy func(string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		refresh.Get()
		state := manager.snapshot(exitNodeService)
		children := []core.Node{
			serviceRowView(cx, manager, exitNodeService, locales.ExitNode(cx), locales.SelfKey(cx), lucide.Waypoints),
		}
		address := string(state.address)
		enabled := state.phase == phaseRunning && address != ""
		colors := ui.ColorsOf(cx)
		children = append(children,
			core.View{Class: "mx-4 h-px bg-neutral-100 dark:bg-neutral-800"},
			core.View{Class: "px-4 py-2.5 flex-row items-center gap-2", Children: []core.Node{
				ui.Input{
					Value:    func() string { return address },
					Readonly: true,
					Disabled: func() bool { return !enabled },
					Class:    "min-w-0 flex-1 font-mono text-xs",
					StyleFunc: func() core.Style {
						if copied.Get() {
							return core.Style{
								Background:  ui.Mix(colors.Field(), colors.Accent(), 0.22),
								BorderColor: colors.Accent(),
							}
						}
						return core.Style{}
					},
				},
				ui.Button{Text: locales.CopyAddress(cx), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: func() bool { return !enabled }, OnPress: func() {
					if enabled {
						onCopy(address)
					}
				}},
			}},
		)
		return core.View{Class: "rounded-xl border border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-900", Children: children}
	})
}

func serviceRowView(cx *core.Scope, manager *serviceManager, id serviceID, title, description string, iconFn func() *core.SVG, extraActions ...core.Node) core.Node {
	state := manager.snapshot(id)
	children := []core.Node{
		serviceHeaderRow(cx, manager, id, title, description, iconFn, extraActions...),
	}
	if state.err != "" {
		children = append(children, errorBanner(state.err))
	}
	return core.View{Class: "px-4 py-3.5 gap-2", Children: children}
}

func serviceHeaderRow(cx *core.Scope, manager *serviceManager, id serviceID, title, description string, iconFn func() *core.SVG, extraActions ...core.Node) core.Node {
	state := manager.snapshot(id)
	actions := append(phaseIndicatorNodes(cx, state.phase), extraActions...)
	actions = append(actions,
		ui.Switch{Checked: func() bool { return manager.snapshot(id).active() },
			Disabled: func() bool { return manager.snapshot(id).phase == phaseStopping },
			OnChange: func(on bool) {
				if on {
					manager.start(id)
				} else {
					manager.stop(id)
				}
			}, Label: title},
	)
	return core.View{Class: "flex-row items-center gap-3", Children: []core.Node{
		core.View{Class: "h-8 w-8 items-center justify-center rounded-lg bg-neutral-100 dark:bg-neutral-800", Children: []core.Node{
			core.Icon{SVG: iconFn(), Class: "size-4 text-neutral-600 dark:text-neutral-300"},
		}},
		core.View{Class: "min-w-0 flex-1 gap-0.5", Children: []core.Node{
			core.Text{Class: "text-sm font-semibold text-neutral-900 dark:text-white", Content: title},
			core.Text{Class: "text-xs text-neutral-500 dark:text-neutral-400", Content: description},
		}},
		core.View{Class: "flex-row items-center gap-2", Children: actions},
	}}
}

func phaseIndicatorNodes(cx *core.Scope, phase servicePhase) []core.Node {
	switch phase {
	case phaseStarting:
		return []core.Node{ui.Spinner{Size: 12, LineWidth: 1.5, Label: locales.StatusStarting(cx)}}
	case phaseStopping:
		return []core.Node{ui.Spinner{Size: 12, LineWidth: 1.5, Label: locales.StatusStopping(cx)}}
	case phaseFailed:
		return []core.Node{ui.Badge{Text: locales.StatusFailed(cx), Variant: ui.BadgeDanger}}
	default:
		return nil
	}
}

func errorBanner(msg string) core.Node {
	return core.View{Class: "rounded-lg bg-red-50 px-3 py-2 dark:bg-red-950/50", Children: []core.Node{
		core.Text{Class: "text-xs text-red-700 dark:text-red-300", Content: msg},
	}}
}

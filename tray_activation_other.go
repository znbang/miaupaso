//go:build !windows

package main

import "github.com/egoist/mygo"

func registerTrayActivation(tray *mygo.Tray, show func()) {
	tray.OnClick(show)
}

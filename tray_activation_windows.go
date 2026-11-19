package main

import (
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
)

var getDoubleClickTime = windows.NewLazySystemDLL("user32.dll").NewProc("GetDoubleClickTime")

func registerTrayActivation(tray *mygo.Tray, show func()) {
	doubleClickDelay := 500 * time.Millisecond
	if millis, _, _ := getDoubleClickTime.Call(); millis != 0 {
		doubleClickDelay = time.Duration(millis) * time.Millisecond
	}
	var lastClick time.Time
	tray.OnClick(func() {
		now := time.Now()
		if !lastClick.IsZero() && now.Sub(lastClick) <= doubleClickDelay {
			lastClick = time.Time{}
			show()
			return
		}
		lastClick = now
	})
}

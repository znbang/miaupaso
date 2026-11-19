package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/tailscale/tailcat"
)

// The view runs without a native window, as a user's window would.
func TestView(t *testing.T) {
	a := &app{manager: newServiceManager(nil)}
	tt := ui.NewTester(a.view, 520, 360)
	for _, want := range []string{"SOCKS5 代理 (home)", "SOCKS5 代理 (bento)", "Tailcat Exit Node", "使用 default 伺服器金鑰", "已停止"} {
		if !tt.HasText(want) {
			t.Errorf("view is missing %q; texts %q", want, tt.Texts())
		}
	}
}

func TestExitNodeAddressCopy(t *testing.T) {
	a := &app{manager: newServiceManager(nil)}
	tt := ui.NewTester(a.view, 460, 460)
	service := a.manager.services[exitNodeService]
	service.phase = phaseStarting
	tt.Frame()
	address := tailcat.Addr("tc" + strings.Repeat("a", 160))
	a.manager.ready(exitNodeService, service.generation, address)
	tt.Frame()
	if err := tt.Click("複製連線位址"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != string(address) {
		t.Fatalf("clipboard = %q, want %q", got, address)
	}
	service.phase = phaseStopped
	tt.Frame()
	if tt.HasText("複製連線位址") {
		t.Fatal("stopped exit node still offers its address")
	}
}

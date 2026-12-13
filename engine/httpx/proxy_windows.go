package httpx

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// osProxy reads the Windows proxy settings (not a PAC script).
func osProxy() (httpProxy, httpsProxy, bypass string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if on, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || on == 0 {
		return
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	bypass, _, _ = k.GetStringValue("ProxyOverride")
	if !strings.Contains(server, "=") {
		return server, server, bypass
	}
	for _, part := range strings.Split(server, ";") {
		switch scheme, addr, _ := strings.Cut(part, "="); scheme {
		case "http":
			httpProxy = addr
		case "https":
			httpsProxy = addr
		}
	}
	return
}

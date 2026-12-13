//go:build !windows

package httpx

func osProxy() (httpProxy, httpsProxy, bypass string) { return "", "", "" }

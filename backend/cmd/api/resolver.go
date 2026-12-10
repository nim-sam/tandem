package main

import (
	"context"
	"net"
	"os"
	"time"
)

// Android has no /etc/resolv.conf, so Go's own resolver would ask 127.0.0.1:53
// and every lookup would fail. Nothing on the trip path needs DNS (routing is
// on 127.0.0.1); this only keeps the backend's online extras working (weather,
// Google Calendar) when the phone has a connection. (Map tiles are fetched by
// the app's web view, which uses Android's own resolver.)
func init() {
	if _, err := os.Stat("/etc/resolv.conf"); err == nil {
		return
	}
	servers := []string{"1.1.1.1:53", "8.8.8.8:53"}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			var err error
			for _, s := range servers {
				var c net.Conn
				if c, err = d.DialContext(ctx, network, s); err == nil {
					return c, nil
				}
			}
			return nil, err
		},
	}
}

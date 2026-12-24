package cmd

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

type PingHandler struct{}

var pingTargets = []struct{ name, address string }{
	{"Cloudflare (1.1.1.1)", "1.1.1.1:443"},
	{"Discord Gateway", "gateway.discord.gg:443"},
	{"Telegram API", "api.telegram.org:443"},
}

// Ping checks every target at once, so dead hosts share one timeout.
func (h *PingHandler) Ping() (string, error) {
	lines := make([]string, len(pingTargets))
	var wg sync.WaitGroup
	for i, target := range pingTargets {
		wg.Go(func() {
			lines[i] = fmt.Sprintf("• %s: %s\n", target.name, pingHost(target.address))
		})
	}
	wg.Wait()
	return "**Ping results:**\n" + strings.Join(lines, ""), nil
}

func pingHost(host string) string {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return fmt.Sprintf("Unreachable (%s)", err)
	}
	defer conn.Close()
	return fmt.Sprintf("%d ms", time.Since(start).Milliseconds())
}

// h2c 冒烟探针：x/net http2 Transport(AllowHTTP) 明文直连 127.0.0.1:22345/gw/pair。
// 断言非 404（h2c 兼容层生效）：错 token=401。
package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/net/http2"
)

func main() {
	url := os.Args[1]
	tok := os.Args[2]
	tr := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: tr}
	req, _ := http.NewRequest("POST", url+"/gw/pair", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := client.Do(req)
	if err != nil {
		fmt.Printf("H2C-FAIL err=%v\n", err)
		os.Exit(1)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	fmt.Printf("H2C-STATUS=%d H2C-BODY=%s\n", res.StatusCode, string(b))
	if res.StatusCode != 401 {
		os.Exit(1)
	}
	fmt.Println("H2C-OK")
}

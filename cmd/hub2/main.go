//go:build tapskipweb

package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"tapskip.local/client/internal/hostapp"
	"tapskip.local/client/internal/relay"
)

//go:embed webdist/index.html webdist/assets
var assets embed.FS

func run() error {
	var c hostapp.Config
	var directory relay.Directory
	flag.StringVar(&directory.Path, "directory-path", "", "本机只读 PadRelay 清单目录，默认关闭")
	flag.StringVar(&directory.Reader, "directory-reader", "", "已有的 TapSkip 接收账号")
	flag.StringVar(&c.Listen, "listen", hostapp.Loopback, "回环或私网 IP:端口，0 表示自动选端口")
	flag.Func("hostname", "HTTPS 访问的 DNS 主机名，需匹配证书 SAN", func(name string) error {
		if name == "" || c.Hostname != "" {
			return errors.New("需要一个明确的 DNS 主机名")
		}
		c.Hostname = name
		return nil
	})
	flag.StringVar(&c.Data, "data", "./tapskip-data", "独立数据目录")
	flag.BoolVar(&c.Signup, "signup", false, "允许新用户注册")
	flag.StringVar(&c.Cert, "cert", "", "HTTPS 证书链 PEM 文件，私网必填")
	flag.StringVar(&c.Key, "key", "", "HTTPS 私钥 PEM 文件，私网必填")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("只接受命名参数，请查看 -help")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := hostapp.Start(c, assets, directory.New)
	if err != nil {
		return err
	}
	fmt.Println("TAPSKIP_URL=" + s.URL)
	select {
	case <-ctx.Done():
	case err = <-s.Done:
	}
	return errors.Join(err, s.Close())
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "TapSkip Hub:", err)
		os.Exit(1)
	}
}

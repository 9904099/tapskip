// Command bridge2 runs the loopback-only TapSkip desktop bridge in front of a
// remote Hub for local end-to-end verification and Linux testing.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"tapskip.local/client/internal/deskbridge"
)

func run() error {
	upstream := flag.String("upstream", "", "远端 TapSkip HTTPS 站点根地址")
	assets := flag.String("assets", "", "包含 webdist/index.html 的静态资源根目录")
	flag.Parse()
	if *upstream == "" || *assets == "" || flag.NArg() != 0 {
		flag.Usage()
		return errors.New("需要 -upstream 和 -assets，且不要位置参数")
	}
	b, err := deskbridge.Start(*upstream, os.DirFS(*assets))
	if err != nil {
		return err
	}
	fmt.Println("TAPSKIP_URL=" + b.URL)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	return b.Close()
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "TapSkip Bridge:", err)
		os.Exit(1)
	}
}

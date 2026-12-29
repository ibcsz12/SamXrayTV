package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"syscall"
)

// raiseNoFile lifts RLIMIT_NOFILE: Tizen's systemd 231 ignores LimitNOFILE
// in user units, leaving the default 4096 soft limit.
func raiseNoFile() {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		return
	}
	rl.Cur = 65536
	rl.Max = 65536
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		rl.Cur = rl.Max
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rl)
	}
}

func main() {
	raiseNoFile()
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if args[0] == "version" {
			fmt.Println("samxraytv 1.0 (xray 26.12.22)")
			return
		}
		args = args[1:]
	}
	fs := flag.NewFlagSet("samxraytv", flag.ContinueOnError)
	dir := fs.String("dir", "/opt/usr/home/owner/share/samxraytv", "рабочий каталог")
	listen := fs.String("listen", ":18080", "адрес веб-панели")
	noIpt := fs.Bool("no-iptables", false, "не менять iptables (отладка)")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if err := os.MkdirAll(*dir, 0o777); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Chmod(*dir, 0o777)
	os.Setenv("xray.location.asset", *dir)
	os.Setenv("XRAY_LOCATION_ASSET", *dir)
	_ = os.Chdir(*dir)

	app := newApp(*dir, *listen, *noIpt)
	app.log.Logf("samxraytv старт: dir=%s listen=%s iptables=%v", *dir, *listen, !*noIpt)
	go app.autoStart()
	go app.retryLoop()

	srv := &http.Server{Addr: *listen, Handler: app.routes()}
	app.log.Logf("веб-панель слушает %s", *listen)
	if err := srv.ListenAndServe(); err != nil {
		app.log.Logf("http остановлен: %v", err)
		os.Exit(1)
	}
}

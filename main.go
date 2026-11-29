// CFnat Cross：全平台 Cloudflare 优选 IP 与 TCP 中转服务。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"

	"cfnat-cross/internal/app"
	"cfnat-cross/internal/config"
	"cfnat-cross/internal/logx"
	"cfnat-cross/internal/model"
	"cfnat-cross/internal/publish"
	"cfnat-cross/internal/scanner"
	"cfnat-cross/internal/service"
)

var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

const banner = `
   ______ ______       __    ______
  / ____// ____/___  / /_  / ____/________  _____
 / /    / /_  / __ \/ __/ / /   / ___/ __ \/ ___/
/ /___ / __/ / / / / /_  / /___/ /  / /_/ (__  )
\____//_/   /_/ /_/\__/  \____/_/   \____/____/
`

func main() {
	if len(os.Args) < 2 {
		runApp(nil)
		return
	}
	switch os.Args[1] {
	case "run", "web", "start":
		runApp(os.Args[2:])
	case "scan":
		runScan(os.Args[2:])
	case "serve":
		runServe(os.Args[2:])
	case "once":
		runOnce(os.Args[2:])
	case "push":
		runPush(os.Args[2:])
	case "service":
		runService(os.Args[2:])
	case "config":
		runConfig(os.Args[2:])
	case "version", "-v", "--version":
		printVersion()
	case "help", "-h", "--help":
		usage()
	default:
		if strings.HasPrefix(os.Args[1], "-") {
			runApp(os.Args[1:])
			return
		}
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func printVersion() {
	fmt.Printf("cfnat-cross %s (%s) %s/%s\ncommit %s, built %s\n", version, commit, runtime.GOOS, runtime.GOARCH, commit, buildTime)
}

func usage() {
	fmt.Print(banner)
	fmt.Printf(`
CFnat Cross v%s —— Cloudflare 优选 IP / TCP 中转 / 定时下发

用法:
  cfnat                      启动常驻服务（优选 + 转发 + 定时 + 管理界面）
  cfnat run [选项]           同上
  cfnat scan [选项]          只跑一次优选，打印结果并写入 best.txt/best.csv
  cfnat serve [选项]         只启动转发服务（可配合 -scan 先优选）
  cfnat once [选项]          优选一次并执行全部下发，然后退出
  cfnat push [选项]          用最近一次结果重新执行下发
  cfnat service install      安装为 systemd 服务（Linux）
  cfnat service uninstall    卸载 systemd 服务
  cfnat service status       查看服务状态
  cfnat config init          生成默认配置
  cfnat config path          打印配置文件路径
  cfnat version              显示版本

通用选项:
  -data-dir string           数据目录（默认 ./data，也可用 CFNAT_DATA_DIR）
  -verbose                   输出调试日志

scan / once / serve 兼容 cfnat 的参数:
  -addr string               转发监听地址（默认取配置 0.0.0.0:1234）
  -code int                  HTTP 响应状态码（默认 200）
  -colo string               数据中心，逗号分隔，如 HKG,SJC,LAX
  -delay int                 有效延迟上限（毫秒，默认 500）
  -domain string             校验域名（默认 cloudflaremirrors.com/debian）
  -ipnum int                 有效 IP 数（默认 20）
  -ips string                IP 类型 4 或 6（默认 4）
  -num int                   负载 IP 数（默认 10）
  -port int                  转发目标端口（默认 443）
  -random                    是否随机抽样（默认 true）
  -task int                  最大并发（默认 200）
  -tls                       目标端口是否为 TLS（默认 true）

扩展选项:
  -sample int                随机抽样数量（默认 4096）
  -timeout int               单 IP 超时毫秒（默认 3000）
  -f string                  自定义 IP 列表文件（每行 IP、IP:端口 或 CIDR）
  -speed                     下载测速（默认关闭，开启后消耗流量）
  -speed-url string          下载测速地址
  -speed-top int             测速 IP 数（默认 20）
  -speed-time int            单 IP 测速秒数（默认 5）
  -min-speed float           最低下载速度 MB/s
  -rank string               排序依据：latency / speed / score（默认 latency）
  -max-runtime int           整轮最长秒数，0 不限
  -listen string             临时覆盖管理界面监听地址
  -scan                      仅 serve：启动前先优选一次

示例:
  cfnat                                     # 树莓派上直接跑
  cfnat scan -colo HKG -delay 300 -ipnum 10
  cfnat scan -f ips.txt -speed=false
  cfnat serve -addr 0.0.0.0:1234 -scan
  cfnat service install -data-dir /var/lib/cfnat
`, version)
}

type commonFlags struct {
	dataDir string
	verbose bool
	listen  string
}

func registerCommon(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.dataDir, "data-dir", "", "数据目录（默认 ./data）")
	fs.BoolVar(&c.verbose, "verbose", false, "输出调试日志")
	fs.StringVar(&c.listen, "listen", "", "临时覆盖管理界面监听地址")
	return c
}

func peekDataDir(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-data-dir" || a == "--data-dir" {
			if i+1 < len(args) {
				return args[i+1]
			}
		}
		for _, prefix := range []string{"-data-dir=", "--data-dir="} {
			if strings.HasPrefix(a, prefix) {
				return strings.TrimPrefix(a, prefix)
			}
		}
	}
	return ""
}

func resolveDataDir(v string) string {
	if strings.TrimSpace(v) != "" {
		abs, err := filepath.Abs(v)
		if err == nil {
			return abs
		}
		return v
	}
	if env := strings.TrimSpace(os.Getenv("CFNAT_DATA_DIR")); env != "" {
		abs, _ := filepath.Abs(env)
		return abs
	}
	wd, err := os.Getwd()
	if err != nil {
		return "data"
	}
	return filepath.Join(wd, "data")
}

func newLogger(dataDir string, verbose bool) *logx.Logger {
	// 简单轮转：超过 5MB 时备份为 cfnat.log.1。
	logPath := filepath.Join(dataDir, "cfnat.log")
	if st, err := os.Stat(logPath); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(logPath, logPath+".1")
	}
	return logx.New(1200, logPath, verbose)
}

func runApp(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	c := registerCommon(fs)
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	log := newLogger(dataDir, c.verbose)
	defer log.Close()

	a, err := app.New(dataDir, version, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	if c.listen != "" {
		a.OverrideWebListen(c.listen)
	}

	cfg := a.Config()
	fmt.Print(banner)
	fmt.Printf("CFnat Cross %s  数据目录: %s\n", version, dataDir)
	fmt.Printf("管理界面: http://%s   转发地址: %s\n", displayURL(cfg.Web.Listen), cfg.Serve.Addr)
	fmt.Printf("定时优选: %s   IP 池: %d 个\n\n", scheduleText(cfg), len(a.Results()))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := a.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "运行失败:", err)
		os.Exit(1)
	}
}

func scheduleText(cfg *config.Config) string {
	if !cfg.Schedule.Enabled {
		return "已关闭"
	}
	if cfg.Schedule.Interval != "" {
		return "每 " + cfg.Schedule.Interval
	}
	return "cron " + cfg.Schedule.Cron
}

func displayURL(addr string) string {
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}

type scanFlags struct {
	cfg        config.ScanConfig
	addr       string
	file       string
	speed      bool
	speedURL   string
	speedTop   int
	speedTime  int
	minSpeed   float64
	maxRuntime int
	ips        string
}

func registerScanFlags(fs *flag.FlagSet, sc config.ScanConfig) *scanFlags {
	s := &scanFlags{cfg: sc}
	fs.StringVar(&s.cfg.Colo, "colo", sc.Colo, "数据中心，逗号分隔")
	fs.IntVar(&s.cfg.Delay, "delay", sc.Delay, "有效延迟上限（毫秒）")
	fs.IntVar(&s.cfg.IPNum, "ipnum", sc.IPNum, "有效 IP 数")
	fs.IntVar(&s.cfg.Num, "num", sc.Num, "负载 IP 数")
	fs.IntVar(&s.cfg.Task, "task", sc.Task, "最大并发")
	fs.IntVar(&s.cfg.Port, "port", sc.Port, "目标端口")
	fs.BoolVar(&s.cfg.TLS, "tls", sc.TLS, "目标端口是否为 TLS")
	fs.IntVar(&s.cfg.Code, "code", sc.Code, "期望 HTTP 状态码")
	fs.StringVar(&s.cfg.Domain, "domain", sc.Domain, "校验域名")
	fs.StringVar(&s.ips, "ips", fmt.Sprint(sc.IPVersion), "IP 类型 4 或 6")
	fs.BoolVar(&s.cfg.Random, "random", sc.Random, "随机抽样")
	fs.IntVar(&s.cfg.Sample, "sample", sc.Sample, "抽样数量")
	fs.IntVar(&s.cfg.Timeout, "timeout", sc.Timeout, "单 IP 超时毫秒")
	fs.StringVar(&s.file, "f", sc.IPFile, "自定义 IP 列表文件")
	fs.BoolVar(&s.speed, "speed", sc.SpeedTest, "下载测速")
	fs.StringVar(&s.speedURL, "speed-url", sc.SpeedURL, "下载测速地址")
	fs.IntVar(&s.speedTop, "speed-top", sc.SpeedTop, "测速 IP 数")
	fs.IntVar(&s.speedTime, "speed-time", sc.SpeedTime, "单 IP 测速秒数")
	fs.Float64Var(&s.minSpeed, "min-speed", sc.MinSpeed, "最低下载速度 MB/s")
	fs.StringVar(&s.cfg.Rank, "rank", sc.Rank, "排序依据 latency/speed/score")
	fs.IntVar(&s.maxRuntime, "max-runtime", sc.MaxRuntime, "整轮最长秒数")
	fs.StringVar(&s.addr, "addr", "", "转发监听地址（scan 时忽略）")
	return s
}

func (s *scanFlags) apply() config.ScanConfig {
	sc := s.cfg
	sc.Source = "official"
	if strings.TrimSpace(s.file) != "" {
		sc.Source = "file"
		sc.IPFile = s.file
	}
	sc.IPVersion = 4
	if strings.TrimSpace(s.ips) == "6" {
		sc.IPVersion = 6
	}
	sc.SpeedTest = s.speed
	sc.SpeedURL = s.speedURL
	sc.SpeedTop = s.speedTop
	sc.SpeedTime = s.speedTime
	sc.MinSpeed = s.minSpeed
	sc.MaxRuntime = s.maxRuntime
	sc.Normalize()
	return sc
}

func runScan(args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	baseDir := resolveDataDir(peekDataDir(args))
	cfg, err := config.Load(filepath.Join(baseDir, "config.json"))
	if err != nil {
		cfg = config.Default()
	}
	c := registerCommon(fs)
	s := registerScanFlags(fs, cfg.Scan)
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	log := newLogger(dataDir, c.verbose)
	defer log.Close()

	sc := s.apply()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	results, err := scanner.New(sc, log, dataDir).Run(ctx, scanner.Options{}, func(p scanner.Progress) {
		if p.Total > 0 && p.Done%512 == 0 {
			fmt.Fprintf(os.Stderr, "\r%s %d/%d 有效 %d", p.Phase, p.Done, p.Total, p.Valid)
		}
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "优选失败:", err)
		os.Exit(1)
	}
	printResults(results)
	pub := publish.New(cfg, dataDir, log)
	if err := pub.WriteFiles(results); err != nil {
		fmt.Fprintln(os.Stderr, "写入结果失败:", err)
	} else {
		fmt.Printf("\n结果已写入 %s/best.txt、best.csv、best.json\n", dataDir)
	}
}

func runOnce(args []string) {
	fs := flag.NewFlagSet("once", flag.ExitOnError)
	c := registerCommon(fs)
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	log := newLogger(dataDir, c.verbose)
	defer log.Close()
	a, err := app.New(dataDir, version, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	results, err := a.Scan(ctx, "manual", nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "优选失败:", err)
		os.Exit(1)
	}
	printResults(results)
}

func runPush(args []string) {
	fs := flag.NewFlagSet("push", flag.ExitOnError)
	c := registerCommon(fs)
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	log := newLogger(dataDir, c.verbose)
	defer log.Close()
	a, err := app.New(dataDir, version, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	reports, err := a.Push(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "下发失败:", err)
		os.Exit(1)
	}
	for _, r := range reports {
		status := "OK"
		if !r.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %-12s %s\n", status, r.Target, r.Message)
	}
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	baseDir := resolveDataDir(peekDataDir(args))
	cfg, err := config.Load(filepath.Join(baseDir, "config.json"))
	if err != nil {
		cfg = config.Default()
	}
	c := registerCommon(fs)
	s := registerScanFlags(fs, cfg.Scan)
	doScan := fs.Bool("scan", false, "启动前先优选一次")
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	log := newLogger(dataDir, c.verbose)
	defer log.Close()
	a, err := app.New(dataDir, version, log)
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sc := s.apply()
	if *doScan {
		if _, err := a.Scan(ctx, "manual", &sc); err != nil {
			fmt.Fprintln(os.Stderr, "优选失败:", err)
			os.Exit(1)
		}
	}
	serveCfg := a.Config().Serve
	if strings.TrimSpace(s.addr) != "" {
		serveCfg.Addr = s.addr
	}
	if err := a.StartServeWith(serveCfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("转发服务运行中：%s（IP 池 %d 个），Ctrl+C 退出\n", serveCfg.Addr, len(a.Results()))
	<-ctx.Done()
	a.StopServe()
}

func runConfig(args []string) {
	action := "path"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	c := registerCommon(fs)
	_ = fs.Parse(args)
	dataDir := resolveDataDir(c.dataDir)
	switch action {
	case "init":
		cfg, err := config.Load(filepath.Join(dataDir, "config.json"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "初始化配置失败:", err)
			os.Exit(1)
		}
		fmt.Printf("配置文件: %s\n", cfg.Path())
		fmt.Println("可运行 cfnat run 启动服务，或直接编辑该文件。")
	case "path", "show":
		fmt.Println(filepath.Join(dataDir, "config.json"))
	default:
		fmt.Fprintf(os.Stderr, "未知 config 操作: %s（init/path）\n", action)
		os.Exit(2)
	}
}

func runService(args []string) {
	fs := flag.NewFlagSet("service", flag.ExitOnError)
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		args = args[1:]
	}
	dataDir := fs.String("data-dir", "/var/lib/cfnat", "服务数据目录")
	bin := fs.String("bin", "", "二进制路径（默认当前可执行文件）")
	user := fs.String("user", "root", "运行用户")
	_ = fs.Parse(args)
	opts := service.Options{DataDir: *dataDir, Binary: *bin, User: *user}
	var err error
	switch action {
	case "install":
		err = service.Install(opts)
	case "uninstall":
		err = service.Uninstall()
	case "status":
		err = service.Status()
	default:
		err = fmt.Errorf("未知 service 操作: %s（install/uninstall/status）", action)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func printResults(results []model.Result) {
	// 保持 scanner 按 rank 排好的顺序，不能在这里重新按延迟排序，
	// 否则速度优先/综合得分的顺序会被破坏。
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, "#\tIP\t端口\t数据中心\t延迟\t下载速度")
	for i, r := range results {
		speed := "-"
		if r.SpeedMBps > 0 {
			speed = fmt.Sprintf("%.2f MB/s", r.SpeedMBps)
		}
		fmt.Fprintf(w, "%d\t%s\t%d\t%s\t%d ms\t%s\n", i+1, r.IP, r.Port, r.Colo, r.DelayMs, speed)
	}
	_ = w.Flush()
	fmt.Printf("\n共 %d 个有效 IP。\n", len(results))
}

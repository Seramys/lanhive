// lanhive-agent joins a machine to the mesh. Single static binary, no deps.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/seramys/lanhive/server/internal/agent"
)

func main() {
	var (
		coord       = flag.String("coordinator", "", "协调器地址（留空则自动发现）")
		discover    = flag.Bool("discover", false, "在局域网内自动发现协调器")
		printOnly   = flag.Bool("print-discovery", false, "只打印发现的协调器信息然后退出")
		token       = flag.String("token", "", "注册令牌")
		name        = flag.String("name", "", "节点显示名（默认主机名）")
		eng         = flag.String("engine", "ollama", "本地推理引擎: ollama | llamacpp | rpc | none")
		supervise   = flag.Bool("supervise", false, "由 agent 启动并托管引擎进程（默认：引擎没在跑就自动拉起）")
		noSupervise = flag.Bool("no-supervise", false, "禁止 agent 启动引擎（只使用已经跑着的引擎）")
		binDir      = flag.String("bin", "", "引擎可执行文件目录")
		model       = flag.String("model", "", "llamacpp 的 GGUF 路径")
		modelsDir   = flag.String("models-dir", "models", "扫描本地 .gguf 文件的目录（空则不扫描）")
		engPort     = flag.Int("engine-port", 0, "引擎端口（默认按引擎推断）")
		rpcPort     = flag.Int("rpc-port", 50052, "rpc-server 端口（跨机切分用）")
		ctxLen      = flag.Int("ctx", 8192, "上下文长度")
		engAddr     = flag.String("engine-addr", "", "引擎地址（默认按引擎推断）")
		share       = flag.Bool("share", true, "是否共享算力")
		interval    = flag.Duration("interval", 5*time.Second, "心跳间隔")
		noInvites   = flag.Bool("no-invites", false, "不接受局域网内的协调器邀请（只按 -coordinator 加入）")
	)
	flag.Parse()

	// With -discover, actively look for a coordinator. With no address at all,
	// leave it empty: the agent announces itself and waits for a coordinator to
	// invite it, which is what the dashboard's "连接" button does.
	coordinator := *coord
	// Double-clicking the agent (or launching it with no arguments) should just
	// work: look for a coordinator on the LAN instead of waiting to be invited.
	// An explicit -coordinator always wins, and -no-invites keeps a locked-down
	// machine from joining anything it did not name.
	autoDiscover := *discover || (coordinator == "" && !*noInvites)
	if autoDiscover {
		fmt.Println("正在局域网内搜索 Lanhive 协调器…")
		info, err := agent.Discover(4 * time.Second)
		if err != nil {
			if *discover {
				// An explicit -discover that finds nothing is an error the user
				// asked for.
				fmt.Fprintf(os.Stderr, "%v\n", err)
				fmt.Fprintln(os.Stderr, "提示：也可以手动指定 -coordinator http://<协调器IP>:<端口>")
				os.Exit(1)
			}
			// No-argument launch: stay up and wait for a coordinator to invite
			// this machine, which the dashboard's "连接" button does.
			fmt.Fprintln(os.Stderr, "没有自动发现协调器；本机将继续广播，等待协调器主动接入。")
			fmt.Fprintln(os.Stderr, "也可以关闭窗口后运行：lanhive-agent.exe -coordinator http://<协调器IP>:<端口> -token <令牌>")
		} else {
			if *printOnly {
				fmt.Printf("协调器: %s\n令牌:   %s\n", info.Coordinator, info.Token)
				return
			}
			coordinator = info.Coordinator
			if *token == "" {
				*token = info.Token
			}
			fmt.Printf("已发现协调器 %s\n", coordinator)
		}
	}

	// The engine address this agent reports must be reachable from the
	// coordinator on another machine. Reporting 127.0.0.1 made every remote
	// node look local, so the coordinator dialled its own loopback and failed.
	// The engine itself is still contacted over loopback from this machine; the
	// reported address uses this machine's LAN IP.
	//
	// An address is only pre-set when the user named one explicitly. If the
	// engine is not running and cannot be started, the agent clears it instead
	// of advertising a port nobody listens on.
	addr := *engAddr
	if addr == "" && *supervise {
		host := agent.LanHost()
		switch *eng {
		case "ollama":
			addr = fmt.Sprintf("http://%s:11434", host)
		case "llamacpp", "vllm":
			addr = fmt.Sprintf("http://%s:8080", host)
		}
	}

	a := agent.New(agent.Config{
		Coordinator: coordinator,
		Token:       *token,
		Name:        *name,
		Engine:      *eng,
		EngineAddr:  addr,
		Share:       *share,
		Interval:    *interval,
		Supervise:   *supervise,
		BinDir:      *binDir,
		Model:       *model,
		ModelsDir:   *modelsDir,
		EnginePort:  *engPort,
		ContextLen:  *ctxLen,
		RPCPort:     *rpcPort,
		NoInvites:   *noInvites,
		NoSupervise: *noSupervise,
	})
	if err := a.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "agent 退出: %v\n", err)
		pauseOnExit()
		os.Exit(1)
	}
	pauseOnExit()
}

// pauseOnExit keeps a double-clicked console window open after the agent stops,
// so the reason is readable instead of the window vanishing. It is a no-op when
// launched from a terminal with arguments.
func pauseOnExit() {
	if len(os.Args) > 1 {
		return
	}
	fmt.Println("\n按回车键退出…")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

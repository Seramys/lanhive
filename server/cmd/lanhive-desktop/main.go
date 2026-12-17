// Lanhive Desktop: a single double-clickable executable. It starts the
// coordinator, opens a native window, and stops cleanly when the window closes.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/seramys/lanhive/server/internal/desktop"
	"github.com/seramys/lanhive/server/web"
)

func main() {
	var (
		demo     = flag.Bool("demo", false, "载入演示集群（仅用于界面预览，数据是假的）")
		eng      = flag.String("engine", "", "推理引擎: demo | ollama | llamacpp | rpc")
		token    = flag.String("token", "", "节点注册令牌")
		width    = flag.Int("width", 1440, "窗口宽度")
		height   = flag.Int("height", 920, "窗口高度")
		llamaBin = flag.String("llama-bin", "", "llama.cpp 可执行文件目录")
		models   = flag.String("models", "", "GGUF 模型目录")
		model    = flag.String("model", "", "本机 agent 托管的 GGUF 路径（llamacpp 引擎）")
		budgetGB = flag.Float64("model-budget-gb", 0, "模型目录磁盘预算（GB，0 不限制），超出时按 LRU 淘汰")
		devURL   = flag.String("dev", "", "前端开发服务器地址（开发时用）")
		noDemo   = flag.Bool("no-demo", false, "不载入演示集群（连接真实节点）")
	)
	flag.Parse()

	// The app starts empty and fills with real nodes. Demo data is opt-in only:
	// shipping invented devices as the default would make the product look
	// like it is working when it is not.
	demoOn := *demo && !*noDemo

	dataDir := defaultDataDir()
	opts := desktop.Options{
		Title:         "Lanhive · 自适应模型编排器",
		Width:         *width,
		Height:        *height,
		Demo:          demoOn,
		Engine:        *eng,
		Token:         *token,
		DataDir:       dataDir,
		LlamaBin:      *llamaBin,
		Models:        *models,
		ModelBudgetGB: *budgetGB,
		// The local agent supervises this GGUF when the engine is llamacpp, so
		// a single-machine desktop cluster can serve without a coordinator load
		// command.
		LocalModel: *model,
		DevURL:     *devURL,
	}

	if err := desktop.Run(opts, web.Handler()); err != nil {
		fmt.Fprintf(os.Stderr, "Lanhive 启动失败: %v\n", err)
		os.Exit(1)
	}
}

func defaultDataDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		return "."
	}
	return filepath.Join(base, "Lanhive")
}

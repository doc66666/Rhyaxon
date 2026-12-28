// Run the same sandbox preflight as the desktop client, without loading its
// identity, credentials or network stack. No project code is executed.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"time"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fmt.Println("潮生 · 本机工程沙箱自检")
	err := sandbox.Probe(ctx)
	if err == nil {
		fmt.Println("通过。当前账户能启动隔离进程。未发送工程授权。")
	} else {
		detail := sandbox.Diagnostic(err)
		if ctx.Err() != nil {
			detail = "自检超时"
		} else if detail == "" {
			detail = "系统未返回可公开的错误码"
		}
		fmt.Println("工程沙箱不可用。", detail)
	}
	if st, e := os.Stdin.Stat(); e == nil && st.Mode()&os.ModeCharDevice != 0 {
		fmt.Println("按回车退出")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

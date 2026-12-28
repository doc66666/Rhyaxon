package rhyax

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func execTask(c call, cmd string) (string, error) {
	raw, _ := json.Marshal(map[string]string{"command": cmd})
	return c.Tool(c.ctx, functionCall{Name: "run_command", Arguments: string(raw)})
}

func TestTaskShellWritesAndReviewGate(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	id, lead, member := startPair(t, e, p)
	for _, c := range []call{lead, member} {
		info, _ := json.Marshal(workerTools(c.Input, false))
		if !strings.Contains(string(info), `"run_command"`) {
			t.Fatal("no debug shell")
		}
		output, err := execTask(c, "echo "+c.Output+">proof.txt")
		if err != nil || !strings.Contains(output, "已写回") {
			t.Fatal(err, output)
		}
	}
	peer := filepath.Join(member.Output, id, "proof.txt")
	file := filepath.Join(dir, peer)
	before, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(before), member.Output) {
		t.Fatal("missing execution output", err)
	}
	out, err := execTask(lead, `type "%RHYAX_TASKS%\`+peer+`" & echo changed>"%RHYAX_TASKS%\`+peer+`"`)
	if err != nil || !strings.Contains(out, member.Output) {
		t.Fatal("cross-read failed", out, err)
	}
	if data, _ := os.ReadFile(file); string(data) != string(before) {
		t.Fatal("cross-write escaped")
	}
	if _, err = execTaskIn(member, "../private", "echo rejected"); err == nil {
		t.Fatal("invalid cwd")
	}
	if out, err = execTaskIn(member, lead.Home, "type proof.txt & echo altered>proof.txt"); err != nil || !strings.Contains(out, lead.Output) {
		t.Fatal("wrong peer cwd", out, err)
	}
	if original, _ := os.ReadFile(filepath.Join(dir, lead.Home, "proof.txt")); !strings.Contains(string(original), lead.Output) {
		t.Fatal("peer cwd allowed mutation")
	}
	lead.output <- "done"
	member.output <- "done"
	r := p.next(t, "review")
	info, _ := json.Marshal(workerTools(r.Input, false))
	if !strings.Contains(string(info), `"run_command"`) || strings.Contains(string(info), `"write_file"`) {
		t.Fatal("incorrect review capabilities")
	}
	out, err = execTask(r, "echo change>proof.txt & exit /b 13")
	if err != nil || !strings.Contains(out, "exit 13") {
		t.Fatal("no failure evidence", out, err)
	}
	r.output <- finishReview
	fix := p.next(t, "execute")
	if fix.Output != lead.Output || !strings.Contains(fix.Step, "13") {
		t.Fatal("false completion", fix.Step)
	}
	fix.output <- "corrected"
	r = p.next(t, "review")
	if out, err = execTask(r, fmt.Sprintf(`type proof.txt && type "%%RHYAX_TASKS%%\%s"`, peer)); err != nil || !strings.Contains(out, "exit 0") || !strings.Contains(out, lead.Output) || !strings.Contains(out, member.Output) {
		t.Fatal("bad verification", out, err)
	}
	if out, err = r.Tool(r.ctx, functionCall{Name: "run_command", Arguments: `{"command":"exit /b 1","purpose":"probe"}`}); err != nil || !strings.Contains(out, "exit 1") {
		t.Fatal("negative probe", out, err)
	}
	r.output <- finishReview
	state := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	msgs := state.Sessions[0].Messages
	rounds := msgs[len(msgs)-1].Rounds
	if len(rounds) != 2 || len(rounds[0].Commands) < 4 || len(rounds[1].Commands) != 2 || !rounds[1].Commands[0].Review || !rounds[1].Commands[1].Probe {
		t.Fatal("missing evidence", rounds)
	}
}

func execTaskIn(c call, dir, command string) (string, error) {
	raw, _ := json.Marshal(map[string]string{"command": command, "cwd": dir})
	return c.Tool(c.ctx, functionCall{Name: "run_command", Arguments: string(raw)})
}
func TestSingleAxonUsesSandbox(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	send(t, e, "chat", "后台处理，调试程序", "")
	c := p.next(t, "execute")
	out, err := execTask(c, "echo standalone>report.txt")
	if err != nil || !strings.Contains(out, "已写回") {
		t.Fatal(out, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, c.Home, "report.txt"))
	if err != nil || !strings.Contains(string(b), "standalone") {
		t.Fatal(string(b), err)
	}
	c.output <- "complete"
}

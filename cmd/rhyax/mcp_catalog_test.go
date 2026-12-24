//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
)

func trialPython(root, env string) string {
	p := filepath.Join(root, env, "Scripts", "python.exe")
	if _, err := os.Stat(p); err != nil {
		return filepath.Join(root, env, "bin", "python")
	}
	return p
}

// Use real server programs. Only fixture data lives under their working
// directories. Each group is an independently authorized service owner.
func largeMCP(t *testing.T) [][]mc.Config {
	t.Helper()
	old := realMCP(t, "普通")
	root, err := filepath.Abs(os.Getenv("RHYAX_MCP_TOOLS"))
	mustPlan(t, err)
	p := func(name, alias, desc, cap string) mc.Permission {
		return mc.Permission{Name: name, Alias: alias, Description: desc, Capability: cap, Delegated: true}
	}
	files, git, clock := old[0], old[1], old[2]
	files.Tools = append(files.Tools,
		p("read_multiple_files", "batch", "批量打开多个已知路径的档案", "document.lookup"),
		p("search_files", "search", "按文件名模式递归搜索路径", "document.lookup"),
		p("get_file_info", "stat", "查询文件的大小与修改时间", "document.lookup"),
		p("list_directory_with_sizes", "sizes", "按容量列出目录项目", "document.lookup"),
		p("directory_tree", "tree", "浏览嵌套目录树", "document.lookup"))
	for _, q := range []mc.Permission{
		p("git_show", "show", "查看指定提交的完整改动", "version.history"),
		p("git_branch", "branches", "列出本地或远端分支", "version.history"),
		p("git_status", "status", "查看工作树状态", "version.history"),
		p("git_diff", "diff", "比较目标版本与工作树差异", "version.history"),
		p("git_diff_summary", "summary", "统计各文件变动行数", "version.history"),
		p("git_diff_unstaged", "unstaged", "查看尚未暂存的变更", "version.history"),
		p("git_diff_staged", "staged", "查看暂存区的变更", "version.history"),
	} {
		q.Fixed = git.Tools[0].Fixed
		git.Tools = append(git.Tools, q)
	}

	// The SQLite catalog contains a mix of valid, cancelled and unrelated rows.
	// Never point this server at an existing user database.
	ledger, books, contacts := t.TempDir(), t.TempDir(), t.TempDir()
	db := trialPython(root, "db")
	sheet := trialPython(root, "sheet")
	setup := func(python, dir, code string) {
		c := exec.CommandContext(t.Context(), python, "-I", "-c", code)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	setup(db, ledger, `import sqlite3
with sqlite3.connect("visits.db") as c:
    c.execute("create table visits(team text, ticket text, category text, state text, quantity integer)")
    c.executemany("insert into visits values(?,?,?,?,?)", [
      ("青屿组","AE-71","成人","已入场",17),("青屿组","AE-72","学生","已入场",9),
      ("青屿组","AE-73","成人","已取消",13),("岭南组","AE-74","学生","已入场",2)])`)
	setup(sheet, books, `from openpyxl import Workbook
w=Workbook()
s=w.active
s.title="展馆入场"
s.append(["标准编号","票种","每人票价（人民币元）"])
s.append(["ZT-68","成人",46])
s.append(["ZT-68","学生",21])
w.save("价目表.xlsx")`)
	sql := mc.Config{ID: "ledger", Command: &mc.Command{Path: db, Dir: ledger, Args: []string{"-c", "from mcp_server_sqlite import main;main()", "--db-path", "visits.db"}}, Tools: []mc.Permission{
		p("list_tables", "tables", "查看入场台账数据库有哪些表", "data.sql"),
		p("describe_table", "columns", "查看入场台账的表结构和字段", "data.sql"),
		p("read_query", "query", "通过 SQL SELECT 查询入场台账记录", "data.sql"),
	}}
	excel := mc.Config{ID: "excel", Command: &mc.Command{Path: sheet, Dir: books, Args: []string{"-m", "excel_mcp", "stdio", "--read-only", "--allow-dir", books}}, Tools: []mc.Permission{
		p("list_workbooks", "books", "列出可用的 Excel 工作簿", "data.spreadsheet"),
		p("describe_workbook", "sheets", "查看价目表工作簿的工作表名称", "data.spreadsheet"),
		p("describe_sheet", "layout", "查看工作表的大小和布局", "data.spreadsheet"),
		p("read_range", "read", "读取 Excel 票价和标准，省略 range 取整张表", "data.spreadsheet"),
		p("find_cells", "find", "按内容搜索匹配的单元格", "data.spreadsheet"),
		p("trace_formula", "trace", "追踪公式的引用关系", "data.spreadsheet"),
	}}
	for i := range excel.Tools {
		if excel.Tools[i].Name != "list_workbooks" {
			excel.Tools[i].Fixed = map[string]any{"path": "价目表.xlsx"}
		}
	}
	// Force a separate graph, including on repeated or concurrent runs.
	graph := filepath.Join(contacts, "graph.jsonl")
	mustPlan(t, os.WriteFile(graph, []byte(`{"type":"entity","name":"青屿组","entityType":"参展机构","observations":["结算联系人：宋苒；机构编号 QY-804。"]}
{"type":"entity","name":"岭南组","entityType":"参展机构","observations":["机构编号 LN-992。"]}
`), 0600))
	mustPlan(t, os.WriteFile(filepath.Join(contacts, "graph.env"), []byte("MEMORY_FILE_PATH="+filepath.ToSlash(graph)+"\n"), 0600))
	memory := mc.Config{ID: "contacts", Command: &mc.Command{Path: files.Command.Path, Dir: contacts, Args: []string{"--env-file=graph.env", filepath.Join(root, "node_modules", "@modelcontextprotocol", "server-memory", "dist", "index.js")}}, Tools: []mc.Permission{
		p("search_nodes", "search", "在机构通讯录知识图谱搜索联系人和机构编号", "directory.contacts"),
		p("open_nodes", "open", "按组名打开通讯录机构资料", "directory.contacts"),
		p("read_graph", "graph", "浏览完整机构关系图", "directory.contacts"),
	}}
	return [][]mc.Config{{files, sql}, {git, memory}, {clock, excel}}
}

// Keep the admission fixture byte-for-byte unchanged. The second scenario
// uses the same tools, backed by a new set of temporary business records.
func wideServices(t *testing.T, scene string) [][]mc.Config {
	groups := largeMCP(t)
	if scene != "setup" {
		return groups
	}
	files, contacts, excel := groups[0][0], groups[1][1], groups[2][1]
	mustPlan(t, os.WriteFile(filepath.Join(files.Command.Dir, "书展货梯开放表.txt"), []byte(
		"1 月 8 日书展货梯开放安排（场馆当地时间）\n"+
			"月白厅 10:45–13:15\n青梧堂 08:30–11:00\n临江厅 09:50–12:30\n"), 0600))
	path := filepath.Join(contacts.Command.Dir, "graph.jsonl")
	records, err := os.ReadFile(path)
	mustPlan(t, err)
	mustPlan(t, os.WriteFile(path, append(records, []byte(`{"type":"entity","name":"栖川书社","entityType":"参展机构","observations":["书展现场联系人：顾桐","1月8日团队可在场时间为场馆当地时间 09:00–13:00。"]}
`)...), 0600))
	cmd := exec.CommandContext(t.Context(), excel.Command.Path, "-I", "-c", `from openpyxl import Workbook
w=Workbook()
s=w.active
s.title="1月8日书展"
s.append(["场地","空档开始（当地）","空档结束（当地）"])
s.append(["青梧堂","08:00","10:30"])
s.append(["月白厅","10:30","13:30"])
s.append(["临江厅","09:40","12:40"])
w.save("场地空档.xlsx")`)
	cmd.Dir = excel.Command.Dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create venue workbook: %s %v", out, err)
	}
	for i := range excel.Tools {
		p := &excel.Tools[i]
		p.Description = strings.NewReplacer("票价和标准", "场地空档", "价目表", "场地排期").Replace(p.Description)
		if p.Fixed != nil {
			p.Fixed["path"] = "场地空档.xlsx"
		}
	}
	return groups
}

func TestMCPSetupServices(t *testing.T) {
	groups := wideServices(t, "setup")
	calls := []struct {
		index            int
		tag, args, match string
	}{
		{0, "mcp.archive.read", `{"path":"书展货梯开放表.txt"}`, "10:45"},
		{1, "mcp.contacts.search", `{"query":"栖川书社"}`, "顾桐"},
		{1, "mcp.excel.read", `{"sheet":"1月8日书展"}`, "09:40"},
	}
	for i, call := range calls {
		configs := []mc.Config{groups[i][call.index]}
		if i == 0 {
			configs = groups[i] // archive and ledger share the same device
		}
		h, err := mc.Open(t.Context(), configs)
		mustPlan(t, err)
		defer h.Close()
		tags := []string{call.tag}
		if i == 0 {
			tags = append(tags, "mcp.ledger.query")
		}
		handles, err := h.Bind(tags, false)
		mustPlan(t, err)
		if i == 0 {
			if len(handles) != 2 {
				t.Fatal("missing ledger or archive grant")
			}
			if got := len(externalTools(handles)); got != 2 {
				t.Fatalf("lost live approvals: %d", got)
			}
			handles, err = h.Bind([]string{call.tag}, false)
			mustPlan(t, err)
		}
		if len(handles) != 1 || handles[0].Tag != call.tag {
			t.Fatal(call.tag)
		}
		value, err := handles[0].Call(t.Context(), json.RawMessage(call.args))
		mustPlan(t, err)
		if !strings.Contains(value, call.match) {
			t.Fatal(call.tag, value)
		}
	}
}

func TestMCPWideServices(t *testing.T) {
	groups := largeMCP(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	total := 0
	for _, cfg := range groups {
		h, err := mc.Open(ctx, cfg)
		mustPlan(t, err)
		handles, err := h.Bind(nil, true)
		mustPlan(t, err)
		total += len(handles)
		t.Log(h.Status())
		for _, v := range h.Status() {
			if len(v.Pending) != 0 || !v.Online {
				t.Error(v)
			}
		}
		calls := map[string][2]string{
			"mcp.ledger.query":    {`{"query":"SELECT * FROM visits WHERE team='青屿组'"}`, "AE-72"},
			"mcp.contacts.search": {`{"query":"青屿组"}`, "QY-804"},
			"mcp.excel.read":      {`{"sheet":"展馆入场"}`, "ZT-68"},
			"mcp.clock.convert":   {`{"source_timezone":"America/New_York","target_timezone":"Asia/Shanghai","date":"2026-12-18","time":"17:45"}`, "06:45"},
			"mcp.history.log":     {`{"max_count":1}`, "R7"},
			"mcp.history.show":    {`{"revision":"R7:rates.md"}`, "全部计费项目"},
			"mcp.archive.read":    {`{"path":"纽约发运单.txt"}`, "BX-731"},
		}
		for _, v := range handles {
			if c, ok := calls[v.Tag]; ok {
				result, err := v.Call(ctx, json.RawMessage(c[0]))
				if err != nil || !strings.Contains(result, c[1]) {
					t.Errorf("%s: %v %s", v.Tag, err, result)
				}
			}
		}
		h.Close()
	}
	if total != 29 {
		t.Fatalf("available tools=%d", total)
	}
}

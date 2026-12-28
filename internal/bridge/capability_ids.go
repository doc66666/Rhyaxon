package bridge

import (
	"slices"
	"strings"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A capability ID is a search term, never an authorization or a device ref.
// Only exact aliases share an ID. Adding vocabulary doesn't rewrite a card.
type capabilityTerm struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	aliases []string
}

var vocabulary = []capabilityTerm{
	{"data.spreadsheet", "电子表格与工作簿", []string{"电子表格", "工作簿", "excel", "xlsx", "表格读取"}},
	{"data.sql", "数据库与台账查询", []string{"数据库查询", "台账查询", "sql", "sqlite"}},
	{"directory.contacts", "通讯录与联系人查询", []string{"通讯录", "联系人查询", "机构通讯录", "联系人目录"}},
	{"time.convert", "世界时钟与时区换算", []string{"时区换算", "时差换算", "时区转换", "世界时间"}},
	{"version.history", "版本历史", []string{"提交记录", "版本记录", "变更历史"}},
	{"sensor.temperature", "温度测量", []string{"温度补测", "测温", "温度读数", "温度采集", "测温探头", "模拟测温", "温度数据模拟测试", "模拟温度读数支持", "温度传感器"}},
	{GPUTemperature, "显卡核心温度", []string{"显卡温度", "gpu温度", "gpu核心温度", "gpu-temperature", GPUCore}},
	{"warehouse.intake.rules", "入库规程", []string{"仓储验收手册", "入库验收规范", "到货验收标准", "入库规程资料检索", "收货规程", "验收手册", "入仓规则"}},
	{"quality.incoming", "来料检验", []string{"值班质检", "来料检验与验收判定", "到货质检", "进货检验", "进料检验", "收货质检", "来料质检", "入库质检", "到货质量把关", "验收判定", "iqc"}},
	{"warehouse.lot", "批次明细", []string{"批次清单", "批次台账", "批次查询"}},
	{"transport.dispatch", "运输调度", []string{"物流值班", "货场调度", "车辆安排", "装车安排", "货场车辆与装车调度", "车辆调度", "物流调度", "派车", "配车"}},
	{"transport.rates", "运费附表", []string{"运价表", "运费费率", "运输费率表"}},
	{"transport.billing", "运费核算", []string{"运输费用核对", "运费核对", "运输费用核算"}},
	{"document.lookup", "资料检索", []string{"文档检索", "资料查询", "查阅资料"}},
	{"document.archive", "文件归档", []string{"归档", "文档归档", "资料归档"}},
	{"software.build", "软件构建", []string{"项目构建", "代码编译", "编译构建", "构建"}},
	{"software.test", "软件测试", []string{"自动化测试", "代码测试", "单元测试", "集成测试"}},
	{"media.transcode", "媒体转码", []string{"视频转码", "音视频转码", "视频编码"}},
	{"data.analysis", "数据分析", []string{"统计分析", "数据统计"}},
	{"finance.reconcile", "财务对账", []string{"账目核对", "对账", "账务核对"}},
}

var capabilityAliases = func() map[string]string {
	out := make(map[string]string)
	for _, term := range vocabulary {
		out[term.ID] = term.ID
		out[term.Label] = term.ID
		for _, alias := range term.aliases {
			out[alias] = term.ID
		}
	}
	return out
}()

// Public list for intent selection contains no device or user information.
func CapabilityCatalog() map[string]string {
	out := map[string]string{}
	for _, v := range vocabulary {
		out[v.ID] = v.Label
	}
	return out
}
func CapabilityID(tag string) string {
	return capabilityAliases[strings.ToLower(strings.TrimSpace(tag))]
}

// Preserve custom labels verbatim. A generic capability does not imply a
// specific one, and tool names and permission scopes never use this function.
func SearchLabels(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if id := CapabilityID(tag); id != "" {
			tag = id
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	return out
}

func CapabilityIDs(r c.Resources) []string {
	var ids []string
	add := func(tag string) {
		if id := CapabilityID(tag); id != "" && !slices.Contains(ids, id) {
			if id == GPUTemperature && !HasDevice(r.Devices, id) {
				return
			}
			ids = append(ids, id)
		}
	}
	for _, tag := range r.Tags {
		add(tag)
	}
	for _, tool := range r.MCP {
		add(tool.Capability)
	}
	if r.Material != "" {
		add("document.lookup")
		if i := strings.LastIndexByte(r.Material, '.'); i > 0 {
			add(r.Material[:i])
		}
	}
	for _, d := range r.Devices {
		if d.Online && !d.Busy && !d.ViewOnly {
			add(DeviceCapability(d))
		}
	}
	slices.Sort(ids)
	return ids
}

func HasLabels(tags, need []string) bool {
	return len(need) == 0 || covers(SearchLabels(tags), SearchLabels(need))
}

func HasCapabilities(r c.Resources, need []string) bool {
	if len(need) == 0 {
		return true
	}
	// Derive from scoped fields, never a claimed ID from a remote peer.
	for _, tag := range need {
		if CapabilityID(tag) == GPUTemperature && !HasDevice(r.Devices, GPUTemperature) {
			return false
		}
	}
	have := append(slices.Clone(r.Tags), CapabilityIDs(r)...)
	return HasLabels(have, need)
}

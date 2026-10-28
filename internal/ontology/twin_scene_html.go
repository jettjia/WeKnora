package ontology

// 受控 HTML 渲染器:把 twinSnapshot 渲染为自包含大屏(内联 CSS/JS,无外部依赖)。
// 只读取快照数据,不执行任何模型生成的代码;实例属性已是掩码态。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
)

type twinHTMLKpi struct {
	Label string
	Value string
	Sub   string
	Class string
}

type twinHTMLObject struct {
	Name       string
	Alias      string
	Count      int
	AlarmCount int
	WarnCount  int
	Tone       string
	X          int
	Y          int
	Delay      string
	Attrs      string
}

type twinHTMLAlarm struct {
	Object string
	Text   string
	Tone   string
}

type twinHTMLBar struct {
	Status string
	Count  int
	Pct    int
	Tone   string
}

type twinHTMLData struct {
	Title        string
	DomainName   string
	Prompt       string
	GeneratedAt  string
	Version      string
	Kpis         []twinHTMLKpi
	Objects      []twinHTMLObject
	Relations    []twinSnapRelation
	Alarms       []twinHTMLAlarm
	Bars         []twinHTMLBar
	Skills       []string
	DataJSON     template.JS
	EntityTotal  int
	ObjectTotal  int
	RelationTotal int
	AlarmTotal   int
	Health       int
}

func twinBarTone(status string) string {
	alarm, warn := twinClassifyStatus(status)
	if alarm {
		return "alarm"
	}
	if warn {
		return "warn"
	}
	lv := strings.ToLower(status)
	if strings.Contains(lv, "normal") || strings.Contains(lv, "online") || strings.Contains(status, "正常") || strings.Contains(status, "在线") {
		return "ok"
	}
	return "idle"
}

func renderTwinSceneHTML(snap *twinSnapshot, skillNames []string) (string, error) {
	data := twinHTMLData{
		Title: snap.Title, DomainName: snap.DomainName, Prompt: snap.Prompt,
		GeneratedAt: snap.GeneratedAt.Format("2006-01-02 15:04:05"), Version: "v1.0.0",
		Relations: snap.Relations, Skills: skillNames,
		EntityTotal: snap.Entities, ObjectTotal: len(snap.Objects),
		RelationTotal: len(snap.Relations), AlarmTotal: snap.AlarmTotal, Health: snap.Health,
	}
	data.Kpis = []twinHTMLKpi{
		{Label: "实体总数", Value: fmt.Sprintf("%d", snap.Entities), Sub: fmt.Sprintf("%d 类对象 · 掩码样本", len(snap.Objects)), Class: "cyan"},
		{Label: "对象类型", Value: fmt.Sprintf("%d", len(snap.Objects)), Sub: "已发布本体对象", Class: "purple"},
		{Label: "关系类型", Value: fmt.Sprintf("%d", len(snap.Relations)), Sub: "三元组关系", Class: "blue"},
		{Label: "样本健康度", Value: fmt.Sprintf("%d%%", snap.Health), Sub: func() string {
			if snap.AlarmTotal > 0 {
				return fmt.Sprintf("告警 %d · 预警 %d", snap.AlarmTotal, snap.WarnTotal)
			}
			return fmt.Sprintf("无告警 · 预警 %d", snap.WarnTotal)
		}(), Class: map[bool]string{true: "emerald", false: "amber"}[snap.AlarmTotal == 0 && snap.Health >= 80]},
	}
	cols := 3
	for i, o := range snap.Objects {
		x := 16 + (i%cols)*32
		y := 16 + (i/cols)*40
		attr := o.Name
		if o.Alias != "" {
			attr = o.Alias
		}
		if len(o.AttrNames) > 0 {
			attr = strings.Join(o.AttrNames, " · ")
		}
		data.Objects = append(data.Objects, twinHTMLObject{
			Name: o.Name, Alias: o.Alias, Count: o.Count, AlarmCount: o.AlarmCount, WarnCount: o.WarnCount,
			Tone: o.Tone, X: x, Y: y, Delay: fmt.Sprintf("%.2fs", float64(i)*0.08), Attrs: attr,
		})
	}
	// 告警清单:每个对象的异常实例首个状态值。
	for _, o := range snap.Objects {
		if len(data.Alarms) >= 8 {
			break
		}
		for _, row := range o.Rows {
			if len(data.Alarms) >= 8 {
				break
			}
			st := twinStatusOf(row)
			alarm, warn := twinClassifyStatus(st)
			if !alarm && !warn {
				continue
			}
			key := ""
			if len(o.Columns) > 0 {
				if v, ok := row[o.Columns[0]]; ok {
					key = fmt.Sprintf("%v", v)
				}
			}
			text := st
			if key != "" {
				text = key + " · " + st
			}
			tone := "warn"
			if alarm {
				tone = "alarm"
			}
			data.Alarms = append(data.Alarms, twinHTMLAlarm{Object: o.Name, Text: text, Tone: tone})
		}
	}
	maxCount := 0
	for _, b := range snap.StatusBars {
		if b.Count > maxCount {
			maxCount = b.Count
		}
	}
	for _, b := range snap.StatusBars {
		pct := 0
		if maxCount > 0 {
			pct = b.Count * 100 / maxCount
			if pct < 6 {
				pct = 6
			}
		}
		data.Bars = append(data.Bars, twinHTMLBar{Status: b.Status, Count: b.Count, Pct: pct, Tone: twinBarTone(b.Status)})
	}
	// 实体明细(点击舞台卡片时抽屉展示;已掩码)
	payload := map[string]any{}
	for _, o := range snap.Objects {
		payload[o.Name] = map[string]any{"columns": o.Columns, "rows": o.Rows, "total": o.Count}
	}
	raw, _ := json.Marshal(payload)
	data.DataJSON = template.JS(strings.ReplaceAll(string(raw), "<", "\\u003c"))

	var buf bytes.Buffer
	if err := twinSceneTmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

var twinSceneTmpl = template.Must(template.New("twin").Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>{{.Title}}</title>
<style>
  *{box-sizing:border-box;margin:0;padding:0}
  html,body{height:100%}
  body{background:#04070f;color:#dbe4f5;font-family:"PingFang SC","Microsoft YaHei",-apple-system,"Segoe UI",sans-serif;overflow:hidden}
  body::before{content:"";position:fixed;inset:0;pointer-events:none;z-index:1;background:
    radial-gradient(900px 420px at 18% -10%, rgba(34,211,238,.10), transparent 60%),
    radial-gradient(760px 400px at 88% 112%, rgba(124,77,255,.10), transparent 60%)}
  .app{height:100%;display:flex;flex-direction:column;position:relative;z-index:2}
  header{height:58px;flex:none;display:flex;align-items:center;justify-content:space-between;padding:0 18px;
    border-bottom:1px solid rgba(56,189,248,.16);background:linear-gradient(180deg,rgba(9,16,32,.96),rgba(6,11,24,.9))}
  .brand{display:flex;align-items:center;gap:10px;min-width:0}
  .logo{width:30px;height:30px;border-radius:9px;display:grid;place-items:center;flex:none;
    background:linear-gradient(135deg,rgba(34,211,238,.32),rgba(124,77,255,.22));border:1px solid rgba(34,211,238,.45);
    box-shadow:0 0 18px rgba(34,211,238,.3);color:#a5f3fc;font-size:15px}
  h1{font-size:14px;letter-spacing:.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;max-width:46vw}
  .domain{font-size:10px;color:#7dd3fc;border:1px solid rgba(56,189,248,.35);background:rgba(8,47,73,.5);
    padding:2px 8px;border-radius:999px;white-space:nowrap}
  .meta{display:flex;align-items:center;gap:14px;font-size:11px;color:#7c8db5;font-family:ui-monospace,Menlo,monospace}
  .live{display:flex;align-items:center;gap:6px;color:#34d399}
  .live i{width:7px;height:7px;border-radius:50%;background:#34d399;box-shadow:0 0 8px #34d399;animation:bp 2s infinite}
  @keyframes bp{0%,100%{box-shadow:0 0 0 0 rgba(52,211,153,.5)}55%{box-shadow:0 0 0 5px rgba(52,211,153,0)}}
  .kpis{flex:none;display:grid;grid-template-columns:repeat(4,1fr);gap:10px;padding:12px 16px}
  .kpi{position:relative;padding:10px 14px;border-radius:12px;background:linear-gradient(165deg,rgba(17,28,54,.9),rgba(9,15,32,.92));
    border:1px solid rgba(56,189,248,.16);overflow:hidden}
  .kpi::after{content:"";position:absolute;left:0;top:0;bottom:0;width:3px;background:linear-gradient(180deg,#22d3ee,#6366f1);opacity:.8}
  .kpi span{font-size:10px;color:#7c8db5;letter-spacing:.6px}
  .kpi b{display:block;font-size:24px;font-family:ui-monospace,Menlo,monospace;margin:2px 0;color:#67e8f9}
  .kpi b.purple{color:#c4b5fd}.kpi b.blue{color:#93c5fd}.kpi b.emerald{color:#6ee7b7}.kpi b.amber{color:#fcd34d}
  .kpi small{font-size:10px;color:#5d6c91}
  main{flex:1;display:flex;gap:12px;padding:0 16px 14px;min-height:0}
  .stage{flex:1;min-width:0;display:flex;flex-direction:column;border-radius:14px;overflow:hidden;
    border:1px solid rgba(56,189,248,.2);background:linear-gradient(180deg,rgba(8,14,30,.92),rgba(5,9,20,.96));position:relative}
  .stage-h{flex:none;height:38px;display:flex;align-items:center;justify-content:space-between;padding:0 14px;
    border-bottom:1px solid rgba(56,189,248,.12);font-size:11px;color:#9fb0d0;background:rgba(8,14,30,.7)}
  .stage-h b{color:#e2e8f0;font-size:12px}
  .stage-h span{font-family:ui-monospace,monospace;color:#38bdf8;font-size:10px}
  .floor{position:absolute;inset:38px 0 0 0;overflow:hidden}
  .floor::before{content:"";position:absolute;left:-22%;right:-22%;bottom:-32%;height:150%;
    background-image:linear-gradient(rgba(56,189,248,.12) 1px,transparent 1px),linear-gradient(90deg,rgba(56,189,248,.12) 1px,transparent 1px);
    background-size:54px 54px;transform:perspective(760px) rotateX(57deg);transform-origin:50% 100%}
  .scan{position:absolute;inset:0;background:linear-gradient(180deg,transparent 0%,rgba(34,211,238,.06) 48%,transparent 55%);
    animation:scan 7s linear infinite;pointer-events:none}
  @keyframes scan{0%{transform:translateY(-60%)}100%{transform:translateY(60%)}}
  .belt{position:absolute;left:5%;right:5%;bottom:7%;height:10px;border-radius:6px;
    background:repeating-linear-gradient(90deg,rgba(34,211,238,.28) 0 14px,rgba(34,211,238,.06) 14px 28px);
    box-shadow:0 0 20px rgba(34,211,238,.22);animation:belt 1.4s linear infinite}
  @keyframes belt{to{background-position:28px 0}}
  .cell{position:absolute;left:calc(var(--x)*1%);top:calc(var(--y)*1%);transform:translate(-50%,-50%);
    animation:rise .7s cubic-bezier(.2,.8,.3,1) both;animation-delay:var(--d)}
  @keyframes rise{from{opacity:0;transform:translate(-50%,-38%)}to{opacity:1;transform:translate(-50%,-50%)}}
  .machine{width:172px;padding:11px 12px 10px;border-radius:12px;cursor:pointer;position:relative;
    background:linear-gradient(160deg,#111c38,#0a1123);border:1px solid rgba(56,189,248,.28);
    box-shadow:0 18px 38px rgba(0,0,0,.5),inset 0 1px 0 rgba(148,197,255,.12);transition:transform .18s,box-shadow .18s}
  .machine:hover{transform:translateY(-3px);box-shadow:0 22px 44px rgba(0,0,0,.55),0 0 22px rgba(34,211,238,.18)}
  .machine::before{content:"";position:absolute;top:0;left:12px;right:12px;height:2px;border-radius:2px;
    background:linear-gradient(90deg,#22d3ee,#6366f1);opacity:.85}
  .machine.alarm{border-color:rgba(244,63,94,.6);box-shadow:0 18px 38px rgba(0,0,0,.5),0 0 26px rgba(244,63,94,.28)}
  .machine.alarm::before{background:linear-gradient(90deg,#f43f5e,#fb7185)}
  .machine.warn{border-color:rgba(245,158,11,.55);box-shadow:0 18px 38px rgba(0,0,0,.5),0 0 22px rgba(245,158,11,.22)}
  .machine.warn::before{background:linear-gradient(90deg,#f59e0b,#fbbf24)}
  .machine.idle{opacity:.78;border-color:rgba(100,116,139,.4)}
  .machine h4{font-size:12px;color:#e2e8f0;display:flex;align-items:center;gap:7px;margin-bottom:5px;
    white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .led{width:7px;height:7px;border-radius:50%;background:#34d399;box-shadow:0 0 7px #34d399;flex:none}
  .alarm .led{background:#f43f5e;box-shadow:0 0 8px #f43f5e;animation:bp 1.6s infinite}
  .warn .led{background:#fbbf24;box-shadow:0 0 8px #fbbf24}
  .idle .led{background:#64748b;box-shadow:none}
  .machine p{font-size:10px;color:#7c8db5;font-family:ui-monospace,monospace;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .machine .row{display:flex;align-items:center;justify-content:space-between;margin-top:6px;font-size:10px}
  .machine .cnt{color:#67e8f9;font-family:ui-monospace,monospace}
  .machine .badge{padding:1px 6px;border-radius:999px;border:1px solid rgba(244,63,94,.45);color:#fda4af;background:rgba(76,5,25,.6);font-size:9px}
  .machine .badge.w{color:#fcd34d;border-color:rgba(245,158,11,.4);background:rgba(69,26,3,.55)}
  aside{width:330px;flex:none;display:flex;flex-direction:column;gap:10px;min-height:0;overflow:auto}
  .panel{border-radius:12px;border:1px solid rgba(56,189,248,.14);background:linear-gradient(170deg,rgba(11,19,38,.92),rgba(7,12,26,.94));padding:11px 12px}
  .panel h3{font-size:10px;letter-spacing:1px;color:#7c8db5;margin-bottom:9px;display:flex;justify-content:space-between}
  .panel h3 b{color:#38bdf8;font-family:ui-monospace,monospace;font-weight:600}
  .bar{margin-bottom:7px}
  .bar .t{display:flex;justify-content:space-between;font-size:10px;color:#a9b8d8;margin-bottom:3px;font-family:ui-monospace,monospace}
  .bar .track{height:6px;border-radius:4px;background:rgba(30,41,59,.7);overflow:hidden}
  .bar .fill{height:100%;border-radius:4px;background:linear-gradient(90deg,#22d3ee,#3b82f6);width:0;transition:width .8s ease}
  .bar .fill.alarm{background:linear-gradient(90deg,#f43f5e,#fb7185)}
  .bar .fill.warn{background:linear-gradient(90deg,#f59e0b,#fbbf24)}
  .bar .fill.idle{background:linear-gradient(90deg,#64748b,#94a3b8)}
  .alarm-row{display:flex;gap:7px;padding:6px 7px;border-radius:8px;background:rgba(30,10,20,.45);border:1px solid rgba(244,63,94,.18);margin-bottom:6px;font-size:10px}
  .alarm-row.warn{background:rgba(45,28,4,.4);border-color:rgba(245,158,11,.2)}
  .alarm-row .dot{width:6px;height:6px;border-radius:50%;background:#f43f5e;margin-top:4px;flex:none}
  .alarm-row.warn .dot{background:#fbbf24}
  .alarm-row b{color:#e2e8f0;font-weight:600}
  .alarm-row span{color:#94a3b8;display:block;margin-top:1px;font-family:ui-monospace,monospace}
  .rel{display:flex;align-items:center;gap:6px;font-size:10px;color:#9fb0d0;padding:4px 0;border-bottom:1px dashed rgba(56,189,248,.1)}
  .rel:last-child{border-bottom:0}
  .rel b{color:#c4b5fd;font-weight:600}
  .rel i{color:#5d6c91;font-style:normal;font-family:ui-monospace,monospace}
  .chips{display:flex;flex-wrap:wrap;gap:5px}
  .chip{font-size:9px;color:#a5b4fc;border:1px solid rgba(99,102,241,.4);background:rgba(49,46,129,.35);padding:2px 7px;border-radius:999px}
  .empty{font-size:10px;color:#5d6c91;padding:3px 0}
  footer{flex:none;height:32px;display:flex;align-items:center;justify-content:space-between;padding:0 18px;
    border-top:1px solid rgba(56,189,248,.1);font-size:10px;color:#5d6c91;background:rgba(6,10,22,.9)}
  footer .p{max-width:60vw;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .drawer{position:fixed;top:0;right:-430px;width:410px;height:100%;background:#060c1a;border-left:1px solid rgba(56,189,248,.3);
    box-shadow:-30px 0 60px rgba(0,0,0,.55);z-index:60;transition:right .24s ease;display:flex;flex-direction:column}
  .drawer.open{right:0}
  .drawer-h{height:48px;flex:none;display:flex;align-items:center;justify-content:space-between;padding:0 14px;
    border-bottom:1px solid rgba(56,189,248,.16);font-size:12px;color:#e2e8f0}
  .drawer-h button{background:transparent;border:0;color:#94a3b8;font-size:18px;cursor:pointer}
  .drawer-b{flex:1;overflow:auto;padding:12px}
  .drawer-b table{width:100%;border-collapse:collapse;font-size:10px}
  .drawer-b th{color:#7c8db5;text-align:left;font-weight:500;padding:5px 6px;border-bottom:1px solid rgba(56,189,248,.14);position:sticky;top:0;background:#060c1a}
  .drawer-b td{padding:5px 6px;border-bottom:1px solid rgba(30,41,59,.6);color:#cbd5e1;font-family:ui-monospace,monospace;max-width:150px;
    white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .drawer .mask{font-size:9px;color:#5d6c91;padding:8px 2px}
</style>
</head>
<body>
<div class="app">
  <header>
    <div class="brand">
      <div class="logo">◈</div>
      <h1>{{.Title}}</h1>
      <span class="domain">{{.DomainName}}</span>
    </div>
    <div class="meta">
      <span class="live"><i></i>LIVE SNAPSHOT</span>
      <span id="clock">--:--:--</span>
      <span>{{.Version}}</span>
    </div>
  </header>

  <section class="kpis">
    {{range .Kpis}}
    <div class="kpi"><span>{{.Label}}</span><b class="{{.Class}}">{{.Value}}</b><small>{{.Sub}}</small></div>
    {{end}}
  </section>

  <main>
    <section class="stage">
      <div class="stage-h">
        <div><b>全域实体拓扑</b> · {{.DomainName}} <span>· 快照 {{.GeneratedAt}}</span></div>
        <span>{{.EntityTotal}} 实体 / {{.ObjectTotal}} 类对象 / 告警 {{.AlarmTotal}}</span>
      </div>
      <div class="floor">
        <div class="scan"></div>
        <div class="belt"></div>
        {{range .Objects}}
        <div class="cell" style="--x:{{.X}};--y:{{.Y}};--d:{{.Delay}}">
          <div class="machine {{.Tone}}" onclick="openDrawer('{{.Name}}')">
            <h4><span class="led"></span>{{.Name}}</h4>
            <p>{{.Attrs}}</p>
            <div class="row">
              <span class="cnt">{{.Count}} 实例</span>
              {{if gt .AlarmCount 0}}<span class="badge">告警 {{.AlarmCount}}</span>
              {{else if gt .WarnCount 0}}<span class="badge w">预警 {{.WarnCount}}</span>
              {{else}}<span class="cnt">正常</span>{{end}}
            </div>
          </div>
        </div>
        {{end}}
      </div>
    </section>

    <aside>
      <div class="panel">
        <h3>实体状态分布 <b>{{len .Bars}}</b></h3>
        {{range .Bars}}
        <div class="bar">
          <div class="t"><span>{{.Status}}</span><span>{{.Count}}</span></div>
          <div class="track"><div class="fill {{.Tone}}" style="width:{{.Pct}}%"></div></div>
        </div>
        {{else}}<div class="empty">样本实例暂无状态类属性</div>{{end}}
      </div>

      <div class="panel">
        <h3>异常与告警 <b>{{.AlarmTotal}}</b></h3>
        {{range .Alarms}}
        <div class="alarm-row {{if eq .Tone "warn"}}warn{{end}}">
          <span class="dot"></span>
          <div><b>{{.Object}}</b><span>{{.Text}}</span></div>
        </div>
        {{else}}<div class="empty">当前快照未发现告警实体</div>{{end}}
      </div>

      <div class="panel">
        <h3>关系拓扑 <b>{{len .Relations}}</b></h3>
        {{range .Relations}}
        <div class="rel"><b>{{.Name}}</b><i>{{.From}} → {{.To}}</i></div>
        {{else}}<div class="empty">该域暂无已发布关系</div>{{end}}
      </div>

      <div class="panel">
        <h3>已绑定 Skills</h3>
        <div class="chips">{{range .Skills}}<span class="chip">{{.}}</span>{{else}}<span class="empty">—</span>{{end}}</div>
      </div>
    </aside>
  </main>

  <footer>
    <span class="p">需求：{{.Prompt}}</span>
    <span>WeKnora AI Twin Studio · 数据为生成时点快照 · 实例属性已按本体掩码规则脱敏</span>
  </footer>
</div>

<div class="drawer" id="drawer">
  <div class="drawer-h"><span id="drawerTitle">—</span><button onclick="closeDrawer()">×</button></div>
  <div class="drawer-b">
    <div class="mask">实例属性为掩码态样本(最多 12 条/对象)</div>
    <table id="drawerTable"></table>
  </div>
</div>

<script>
  const DATA = {{.DataJSON}};
  function tick(){
    const d=new Date();
    const p=n=>String(n).padStart(2,"0");
    document.getElementById("clock").textContent=d.getFullYear()+"-"+p(d.getMonth()+1)+"-"+p(d.getDate())+" "+p(d.getHours())+":"+p(d.getMinutes())+":"+p(d.getSeconds());
  }
  tick(); setInterval(tick,1000);
  function openDrawer(name){
    const d=DATA[name]; if(!d) return;
    document.getElementById("drawerTitle").textContent=name+" · 实例样本";
    const cols=d.columns&&d.columns.length?d.columns:["(无绑定)"];
    let h="<thead><tr>"+cols.map(c=>"<th>"+esc(c)+"</th>").join("")+"</tr></thead><tbody>";
    (d.rows||[]).forEach(r=>{h+="<tr>"+cols.map(c=>"<td title='"+esc(String(r[c]??""))+"'>"+esc(String(r[c]??"∅"))+"</td>").join("")+"</tr>";});
    if(!(d.rows||[]).length) h+="<tr><td>该对象暂无物理绑定实例</td></tr>";
    h+="</tbody>";
    document.getElementById("drawerTable").innerHTML=h;
    document.getElementById("drawer").classList.add("open");
  }
  function closeDrawer(){document.getElementById("drawer").classList.remove("open")}
  function esc(s){return String(s).replace(/[&<>"']/g,function(c){return {"&":"&amp;","<":"&lt;",">":"&gt;","\"":"&quot;","'":"&#39;"}[c]})}
</script>
</body>
</html>`))
package ontology

// 治理审计与批次收尾后端(§5.6/§5.3.2/§5.4/§v1.9):
//  1. 脱敏候选识别(启发式,步骤④)——属性名/说明/绑定路径 PII 关键词扫描
//  2. 对齐与合并——同域对象重名/包含/同源绑定候选 + 合并执行(属性/口径/关系端点迁移)
//  3. 知识缺口——无属性对象/必填未绑定/孤岛对象/未可答 CQ/空词表/敏感未脱敏
//  4. 版本对比——两版本快照 diff(快照格式向后兼容:新增 attributes 字段)
//  5. 导入导出——域 JSON 包全往返 + 本方言 TTL 解析;导入永远落草稿区(origin=import)
//  6. 图谱实例端点——纯本域子图节点/边 + 两点路径 + 实体详情实时业务数据下推
//  7. 提案评论 + 域授权角色主体(role subject)
//  8. KB 文档抽取候选——挂载知识库文档标题词频 → 词表术语候选

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/dbinspector"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ---- ① 脱敏候选(启发式) ----

type piiRule struct {
	words  []string // ASCII 词(按词边界)与中文子串混用
	level  string   // mask | hash
	reason string
}

var piiRules = []piiRule{
	{[]string{"idcard", "id_card", "identity", "身份证", "证件号"}, MaskHash, "疑似身份证件字段"},
	{[]string{"bank", "cardno", "card_no", "银行卡", "卡号"}, MaskHash, "疑似银行卡/卡号字段"},
	{[]string{"password", "passwd", "secret", "token", "secretkey", "密码", "密钥"}, MaskHash, "疑似凭据/密钥字段"},
	{[]string{"phone", "mobile", "tel", "手机", "电话", "联系方式"}, MaskMask, "疑似手机/电话字段"},
	// "email" alone matched every column of an email table (email_date,
	// email_size, email_status). Require an address-shaped name; a bare
	// "email" field is still caught below.
	{[]string{"email_address", "email_addr", "email_sender", "email_recipient", "邮箱", "电子邮件", "发件人", "收件人"}, MaskMask, "疑似邮箱字段"},
	// "地址"/"address" alone flagged infrastructure fields such as
	// server_address. Keep personal-address spellings only.
	{[]string{"home_address", "home_addr", "street_address", "mailing_address", "家庭地址", "住址", "收货地址", "联系地址"}, MaskMask, "疑似地址字段"},
	{[]string{"birthday", "birth", "生日", "出生"}, MaskMask, "疑似出生日期字段"},
	{[]string{"salary", "income", "工资", "薪资", "收入"}, MaskMask, "疑似薪资/收入字段"},
	{[]string{"姓名", "真实姓名"}, MaskMask, "疑似姓名字段"},
}

// asciiNameWord 匹配独立英文词 name/uname/custname 等(避免 table_name 之类误报时
// 只按「整词」匹配 name 本身;组合词如 customer_name 由 custname/姓名 规则覆盖)。
var asciiNameWord = regexp.MustCompile(`(?:^|[^a-z])(?:real_?name|cust_?omer_?name|user_?name_?full|person_?name|full_?name)(?:[^a-z]|$)`)

var piiMetadataWords = []string{
	"数量", "个数", "大小", "长度", "日期", "时间", "状态", "是否",
	"count", "size", "length", "date", "time", "status", "flag", "num",
}

// piiMetadataOnly reports whether a name/bind describes a count, size, date,
// status or flag rather than a person's data.
func piiMetadataOnly(hay string) bool {
	for _, word := range piiMetadataWords {
		if strings.Contains(hay, word) {
			return true
		}
	}
	return false
}

// unmaskedPIIAttribute finds an attribute that the PII heuristic treats as
// sensitive while its published mask is still plaintext. Query paths use this
// to refuse sending such a value to an agent; masking is an explicit modeling
// decision, not something a read path may silently skip.
func unmaskedPIIAttribute(attrs []Attribute) (Attribute, bool) {
	for _, attr := range attrs {
		if attr.Mask != MaskNone {
			continue
		}
		if level, _ := matchPII(attr.Name, attr.Note, attr.Bind); level != "" {
			return attr, true
		}
	}
	return Attribute{}, false
}

// matchPII returns (level, reason) for one attribute, or "" when not sensitive.
func matchPII(name, note, bind string) (string, string) {
	hay := strings.ToLower(name + " " + note + " " + bind)
	// A bare address column is still sensitive even though the broad "email"
	// keyword was removed to stop flagging email_date/email_size.
	column := bind
	if i := strings.LastIndex(bind, "."); i >= 0 {
		column = bind[i+1:]
	}
	if strings.EqualFold(strings.TrimSpace(name), "email") || strings.EqualFold(strings.TrimSpace(column), "email") {
		return MaskMask, "疑似邮箱字段"
	}
	for _, r := range piiRules {
		// "邮箱数量" is a count, not an address; metadata-shaped fields are not
		// PII even when their name contains "邮箱"/"email".
		if r.reason == "疑似邮箱字段" && piiMetadataOnly(hay) {
			continue
		}
		for _, w := range r.words {
			if strings.Contains(hay, w) {
				return r.level, r.reason
			}
		}
	}
	if asciiNameWord.MatchString(hay) {
		return MaskMask, "疑似姓名字段"
	}
	return "", ""
}

// MaskCandidate is one suggested masking attribute (脱敏候选,治理页④).
type MaskCandidate struct {
	DomainID   string `json:"domainId"`
	DomainName string `json:"domainName"`
	ObjectID   string `json:"objectId"`
	ObjectName string `json:"objectName"`
	AttrID     string `json:"attrId"`
	AttrName   string `json:"attrName"`
	Bind       string `json:"bind"`
	Suggest    string `json:"suggest"` // mask | hash
	Reason     string `json:"reason"`
}

// MaskCandidates scans every attribute not yet masked against the PII heuristics.
func (e *Engine) MaskCandidates(ctx context.Context, tenantID uint64) ([]MaskCandidate, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	domName := map[string]string{}
	for _, d := range domains {
		domName[d.ID] = d.Name
	}
	objs, _ := listT[Object](e.repo, ctx, tenantID, "")
	objMeta := map[string]Object{}
	for _, o := range objs {
		objMeta[o.ID] = o
	}
	var out []MaskCandidate
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		for _, a := range attrs {
			if a.Mask != MaskNone {
				continue
			}
			if level, reason := matchPII(a.Name, a.Note, a.Bind); level != "" {
				out = append(out, MaskCandidate{
					DomainID: o.DomainID, DomainName: domName[o.DomainID],
					ObjectID: o.ID, ObjectName: o.Name,
					AttrID: a.ID, AttrName: a.Name, Bind: a.Bind,
					Suggest: level, Reason: reason,
				})
			}
		}
	}
	return out, nil
}

// ---- ② 对齐与合并 ----

// AlignmentCandidate is one "same concept twice" suspicion (对齐与合并,§5.6 ③).
type AlignmentCandidate struct {
	DomainID    string `json:"domainId"`
	DomainName  string `json:"domainName"`
	Kind        string `json:"kind"` // 重名 | 包含 | 同源绑定
	KeepID      string `json:"keepId"`
	KeepName    string `json:"keepName"`
	MergeID     string `json:"mergeId"`
	MergeName   string `json:"mergeName"`
	Reason      string `json:"reason"`
	SharedAttrs int    `json:"sharedAttrs"`
}

// AlignmentCandidates detects duplicate/similar object pairs per domain.
func (e *Engine) AlignmentCandidates(ctx context.Context, tenantID uint64) ([]AlignmentCandidate, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var out []AlignmentCandidate
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		bindSets := map[string]map[string]bool{}
		for _, o := range objs {
			attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
			set := map[string]bool{}
			for _, a := range attrs {
				if a.Bind != "" {
					set[a.Bind] = true
				}
			}
			bindSets[o.ID] = set
		}
		for i := 0; i < len(objs); i++ {
			for j := i + 1; j < len(objs); j++ {
				a, b := objs[i], objs[j]
				la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
				switch {
				case la == lb:
					keep, merge := a, b
					if b.Status == ObjectPublished && a.Status != ObjectPublished {
						keep, merge = b, a
					}
					out = append(out, AlignmentCandidate{DomainID: d.ID, DomainName: d.Name,
						Kind: "重名", KeepID: keep.ID, KeepName: keep.Name,
						MergeID: merge.ID, MergeName: merge.Name,
						Reason: "同域存在同名对象,建议保留已发布/更早创建的一个"})
				case runeContains(la, lb) || runeContains(lb, la):
					long, short := a, b
					longName, shortName := la, lb
					if len([]rune(shortName)) > len([]rune(longName)) {
						long, short = b, a
					}
					shared := 0
					for bind := range bindSets[short.ID] {
						if bindSets[long.ID][bind] {
							shared++
						}
					}
					out = append(out, AlignmentCandidate{DomainID: d.ID, DomainName: d.Name,
						Kind: "包含", KeepID: long.ID, KeepName: long.Name,
						MergeID: short.ID, MergeName: short.Name,
						Reason:      fmt.Sprintf("名称互为包含(「%s」⊂「%s」)", short.Name, long.Name),
						SharedAttrs: shared})
				default:
					shared := 0
					for bind := range bindSets[a.ID] {
						if bindSets[b.ID][bind] {
							shared++
						}
					}
					minBinds := len(bindSets[a.ID])
					if len(bindSets[b.ID]) < minBinds {
						minBinds = len(bindSets[b.ID])
					}
					if minBinds > 0 && shared == minBinds {
						keep, merge := a, b
						if b.Status == ObjectPublished && a.Status != ObjectPublished {
							keep, merge = b, a
						}
						out = append(out, AlignmentCandidate{DomainID: d.ID, DomainName: d.Name,
							Kind: "同源绑定", KeepID: keep.ID, KeepName: keep.Name,
							MergeID: merge.ID, MergeName: merge.Name,
							Reason:      fmt.Sprintf("两个对象的物理绑定完全同源(%d 个相同字段)", shared),
							SharedAttrs: shared})
					}
				}
			}
		}
	}
	return out, nil
}

func runeContains(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	if len(rb) < 2 || len(rb) >= len(ra) {
		return false
	}
	return strings.Contains(a, b)
}

// MergeObjects folds mergeID into keepID: attributes/metrics move across,
// relation endpoints re-point, the merged object is deleted. Everything is
// recorded as one draft-area change + audit entry.
func (e *Engine) MergeObjects(ctx context.Context, tenantID uint64, userID, keepID, mergeID string) (*Object, error) {
	keep, err := e.repo.GetObject(ctx, tenantID, keepID)
	if err != nil {
		return nil, err
	}
	merge, err := e.repo.GetObject(ctx, tenantID, mergeID)
	if err != nil {
		return nil, err
	}
	if keep.DomainID != merge.DomainID {
		return nil, fmt.Errorf("只能合并同域内的对象")
	}
	if keep.ID == merge.ID {
		return nil, fmt.Errorf("不能合并对象自身")
	}
	err = e.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 属性迁移:目标同名属性已存在则跳过(保留目标定义)
		keepAttrs, _ := e.repo.ListAttributes(ctx, tenantID, keep.ID)
		have := map[string]bool{}
		for _, a := range keepAttrs {
			have[strings.ToLower(a.Name)] = true
		}
		mergeAttrs, _ := e.repo.ListAttributes(ctx, tenantID, merge.ID)
		for _, a := range mergeAttrs {
			if have[strings.ToLower(a.Name)] {
				continue
			}
			if err := tx.Model(&Attribute{}).Where("id = ?", a.ID).Update("object_id", keep.ID).Error; err != nil {
				return err
			}
		}
		// 口径迁移
		if err := tx.Model(&Metric{}).Where("tenant_id = ? AND object_id = ?", tenantID, merge.ID).
			Update("object_id", keep.ID).Error; err != nil {
			return err
		}
		// 关系端点重指向(双向)
		if err := tx.Model(&Relation{}).Where("tenant_id = ? AND from_object_id = ?", tenantID, merge.ID).
			Update("from_object_id", keep.ID).Error; err != nil {
			return err
		}
		if err := tx.Model(&Relation{}).Where("tenant_id = ? AND to_object_id = ?", tenantID, merge.ID).
			Update("to_object_id", keep.ID).Error; err != nil {
			return err
		}
		// SHACL target 重指向
		if err := tx.Model(&Shape{}).Where("tenant_id = ? AND target_object_id = ?", tenantID, merge.ID).
			Update("target_object_id", keep.ID).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", merge.ID).Delete(&Object{}).Error
	})
	if err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, keep.DomainID, userID, "对象", "合并",
		fmt.Sprintf("对象「%s」并入「%s」(属性/口径/关系端点迁移)", merge.Name, keep.Name), OriginManual)
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "object:"+keep.Name,
		map[string]any{"merge": merge.Name, "domain": keep.DomainID})
	// This is a workspace change only; published graphs move at release time.
	return keep, nil
}

// ---- ③ 知识缺口 ----

// Gap is one knowledge-gap finding (知识缺口,§5.6 ⑤).
type Gap struct {
	Kind       string `json:"kind"`     // 对象·无属性 | 必填未绑定 | 关系·孤岛对象 | 能力问题·未可答 | 词表·空词表 | 脱敏·疑似敏感未脱敏
	Severity   string `json:"severity"` // high | mid | low
	DomainID   string `json:"domainId"`
	DomainName string `json:"domainName"`
	TargetID   string `json:"targetId"`
	Title      string `json:"title"`
	Suggestion string `json:"suggestion"`
	GoTo       string `json:"goTo"` // objects|relations|cqs|vocabularies|mask
}

// KnowledgeGaps scans all domains for completeness findings.
func (e *Engine) KnowledgeGaps(ctx context.Context, tenantID uint64) ([]Gap, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var out []Gap
	add := func(kind, severity, domID, domName, targetID, title, suggestion, goTo string) {
		out = append(out, Gap{Kind: kind, Severity: severity, DomainID: domID, DomainName: domName,
			TargetID: targetID, Title: title, Suggestion: suggestion, GoTo: goTo})
	}
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		relCount := map[string]int{}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		for _, r := range rels {
			relCount[r.FromObjectID]++
			relCount[r.ToObjectID]++
		}
		for _, o := range objs {
			attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
			if len(attrs) == 0 {
				add("对象·无属性", "high", d.ID, d.Name, o.ID,
					fmt.Sprintf("对象「%s」还没有任何属性", o.Name),
					"从数据连接读取结构后为对象补齐属性并绑定物理字段", "objects")
				continue
			}
			for _, a := range attrs {
				if a.Required && a.Bind == "" {
					add("必填未绑定", "high", d.ID, d.Name, o.ID,
						fmt.Sprintf("对象「%s」必填属性「%s」未绑定物理字段", o.Name, a.Name),
						"绑定字段后才能通过发布门禁", "objects")
					break
				}
			}
			if len(objs) > 1 && relCount[o.ID] == 0 {
				add("关系·孤岛对象", "mid", d.ID, d.Name, o.ID,
					fmt.Sprintf("对象「%s」与域内其他对象没有任何关系", o.Name),
					"补充关系或确认其确为独立实体", "relations")
			}
		}
		cqs, _ := e.repo.ListCQs(ctx, tenantID, d.ID)
		for _, c := range cqs {
			if c.Status != CQAnswerable {
				sev := "low"
				if c.Status == CQPartial {
					sev = "mid"
				}
				add("能力问题·未可答", sev, d.ID, d.Name, c.ID,
					fmt.Sprintf("能力问题「%s」当前%s", truncRunes(c.Question, 30), cqLabel(c.Status)),
					"补充 trace 命中的概念/属性/关系", "cqs")
			}
		}
		vocabs, _ := e.repo.ListVocabularies(ctx, tenantID, d.ID)
		for _, v := range vocabs {
			terms, _ := e.repo.ListTerms(ctx, tenantID, v.ID)
			if len(terms) == 0 {
				add("词表·空词表", "low", d.ID, d.Name, v.ID,
					fmt.Sprintf("词表「%s」还没有任何术语", v.Name),
					"批量粘贴导入或从知识库文档抽取候选", "vocabularies")
			}
		}
	}
	// 脱敏缺口(复用候选扫描)
	masks, _ := e.MaskCandidates(ctx, tenantID)
	for _, m := range masks {
		sev := "mid"
		if m.Suggest == MaskHash {
			sev = "high"
		}
		add("脱敏·疑似敏感未脱敏", sev, m.DomainID, m.DomainName, m.AttrID,
			fmt.Sprintf("「%s.%s」%s", m.ObjectName, m.AttrName, m.Reason),
			"在对象工作台设置脱敏三态(掩码/哈希)", "mask")
	}
	sev := map[string]int{"high": 0, "mid": 1, "low": 2}
	sort.Slice(out, func(i, j int) bool { return sev[out[i].Severity] < sev[out[j].Severity] })
	return out, nil
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---- ④ 版本对比 ----

// VersionDiff is the structured diff of two version snapshots.
type VersionDiff struct {
	FromVersion string   `json:"fromVersion"`
	ToVersion   string   `json:"toVersion"`
	Objects     DiffList `json:"objects"`
	Relations   DiffList `json:"relations"`
	Attributes  DiffList `json:"attributes"`
	Actions     DiffList `json:"actions"`
}

type DiffList struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// CompareVersions diffs two tenant version snapshots (版本对比弹层,v1.9).
func (e *Engine) CompareVersions(ctx context.Context, tenantID uint64, aID, bID string) (*VersionDiff, error) {
	va, err := e.repo.GetVersion(ctx, tenantID, aID)
	if err != nil {
		return nil, err
	}
	vb, err := e.repo.GetVersion(ctx, tenantID, bID)
	if err != nil {
		return nil, err
	}
	var sa, sb elementState
	if err := json.Unmarshal(va.Snapshot, &sa); err != nil {
		return nil, fmt.Errorf("版本 %s 快照解析失败: %w", va.Version, err)
	}
	if err := json.Unmarshal(vb.Snapshot, &sb); err != nil {
		return nil, fmt.Errorf("版本 %s 快照解析失败: %w", vb.Version, err)
	}
	diff := &VersionDiff{FromVersion: va.Version, ToVersion: vb.Version}
	diffByKey(sa.Objects, sb.Objects, func(o Object) string { return o.DomainID + "/" + o.Name },
		func(o Object) string { return o.Name },
		func(o Object) string { return diffSig(o.Description, o.ParentID, o.Status, o.SortGroup) },
		&diff.Objects)
	diffByKey(sa.Relations, sb.Relations, func(r Relation) string { return r.DomainID + "/" + r.Name },
		func(r Relation) string { return r.Name },
		func(r Relation) string {
			return diffSig(r.Description, r.FromObjectID, r.ToObjectID, r.ViaType, r.ViaNote, r.Status)
		},
		&diff.Relations)
	diffByKey(sa.Actions, sb.Actions, func(a Action) string { return a.DomainID + "/" + a.Name },
		func(a Action) string { return a.Name },
		func(a Action) string { return diffSig(a.Description, a.Risk, a.Status) },
		&diff.Actions)
	// 属性(2026-09 起快照包含 attributes;旧版本快照为空 → 显示为「(旧快照未记录属性)」)
	if sa.Attributes != nil || sb.Attributes != nil {
		diffByKey(sa.Attributes, sb.Attributes, func(a Attribute) string { return a.ObjectID + "/" + a.Name },
			func(a Attribute) string { return a.Name },
			func(a Attribute) string { return diffSig(a.Type, a.Required, a.Bind, a.Mask, a.Note) },
			&diff.Attributes)
	} else {
		diff.Attributes = DiffList{Changed: []string{"(旧版本快照未记录属性,仅对比对象/关系/行动)"}}
	}
	return diff, nil
}

func diffSig(fields ...any) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, fmt.Sprintf("%v", f))
	}
	return strings.Join(parts, "|")
}

func diffByKey[T any](a, b []T, key func(T) string, label func(T) string, sig func(T) string, out *DiffList) {
	ma, mb := map[string]T{}, map[string]T{}
	for _, v := range a {
		ma[key(v)] = v
	}
	for _, v := range b {
		mb[key(v)] = v
	}
	for k, v := range mb {
		if _, ok := ma[k]; !ok {
			out.Added = append(out.Added, label(v))
		} else if sig(ma[k]) != sig(v) {
			out.Changed = append(out.Changed, label(v))
		}
	}
	for k, v := range ma {
		if _, ok := mb[k]; !ok {
			out.Removed = append(out.Removed, label(v))
		}
	}
	if out.Added == nil {
		out.Added = []string{}
	}
	if out.Removed == nil {
		out.Removed = []string{}
	}
	if out.Changed == nil {
		out.Changed = []string{}
	}
}

// ---- ⑤ 导入导出 ----

// DomainPackage is the export/import interchange format (导出面板/导入向导).
type DomainPackage struct {
	Format       string               `json:"format"` // weknora-ontology-package/1
	ExportedAt   time.Time            `json:"exportedAt"`
	Domain       Domain               `json:"domain"`
	Objects      []Object             `json:"objects"`
	Attributes   []Attribute          `json:"attributes"`
	Metrics      []Metric             `json:"metrics"`
	Relations    []Relation           `json:"relations"`
	Actions      []Action             `json:"actions"`
	Vocabularies []VocabularyExport   `json:"vocabularies"`
	Shapes       []Shape              `json:"shapes"`
	CQs          []CompetencyQuestion `json:"cqs"`
}

// VocabularyExport carries one vocabulary with its terms.
type VocabularyExport struct {
	Vocabulary Vocabulary       `json:"vocabulary"`
	Terms      []VocabularyTerm `json:"terms"`
}

// ExportDomain builds the JSON package for one domain.
func (e *Engine) ExportDomain(ctx context.Context, tenantID uint64, domainID string) (*DomainPackage, error) {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	pkg := &DomainPackage{Format: "weknora-ontology-package/1", ExportedAt: time.Now(), Domain: *d}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	pkg.Objects = objs
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		pkg.Attributes = append(pkg.Attributes, attrs...)
		metrics, _ := e.repo.ListMetrics(ctx, tenantID, o.ID)
		pkg.Metrics = append(pkg.Metrics, metrics...)
	}
	pkg.Relations, _ = e.repo.ListRelations(ctx, tenantID, domainID)
	pkg.Actions, _ = e.repo.ListActions(ctx, tenantID, domainID)
	vocabs, _ := e.repo.ListVocabularies(ctx, tenantID, domainID)
	for _, v := range vocabs {
		terms, _ := e.repo.ListTerms(ctx, tenantID, v.ID)
		pkg.Vocabularies = append(pkg.Vocabularies, VocabularyExport{Vocabulary: v, Terms: terms})
	}
	pkg.Shapes, _ = e.repo.ListShapes(ctx, tenantID, domainID)
	pkg.CQs, _ = e.repo.ListCQs(ctx, tenantID, domainID)
	return pkg, nil
}

// ImportPreview is the step-② diff of an import against the current draft.
type ImportPreview struct {
	Format     string          `json:"format"` // package | ttl
	DomainName string          `json:"domainName"`
	Objects    ImportCounts    `json:"objects"`
	Attributes ImportCounts    `json:"attributes"`
	Relations  ImportCounts    `json:"relations"`
	Actions    ImportCounts    `json:"actions"`
	Metrics    ImportCounts    `json:"metrics"`
	VocabTerms ImportCounts    `json:"vocabTerms"`
	CQs        ImportCounts    `json:"cqs"`
	Notes      []string        `json:"notes"`
	added      map[string]bool // 内部:apply 阶段防重(对象名)
}

type ImportCounts struct {
	New     int      `json:"new"`
	Skipped int      `json:"skipped"`
	Updated int      `json:"updated"`
	Detail  []string `json:"detail"`
}

// parseImport turns package-JSON / our-dialect TTL / JSON-LD into a normalized package.
// format 为 "auto" 或空时按内容嗅探({开头且含 @context/@graph → jsonld;其余 JSON → 包;否则 TTL)。
func parseImport(format, content string) (*DomainPackage, error) {
	if format == "" || format == "auto" {
		format = sniffImportFormat(content)
	}
	switch format {
	case "package", "json":
		var pkg DomainPackage
		if err := json.Unmarshal([]byte(content), &pkg); err != nil {
			return nil, fmt.Errorf("JSON 包解析失败: %w", err)
		}
		if len(pkg.Objects) == 0 && len(pkg.Relations) == 0 && len(pkg.Vocabularies) == 0 {
			return nil, fmt.Errorf("包里没有可导入的本体元素")
		}
		// Validate package-local stable references before any draft writes. Runtime
		// evidence is not a package field and is never imported.
		for _, cq := range pkg.CQs {
			spec, err := parseCQVerificationSpec(cq.VerificationSpec)
			if err != nil {
				return nil, err
			}
			if err := validateCQVerificationSpec(spec, pkg.Domain.ID, pkg.Objects, pkg.Attributes); err != nil {
				return nil, err
			}
		}
		return &pkg, nil
	case "ttl":
		pkg, err := parseTTLImport(content)
		if err != nil {
			return nil, err
		}
		return pkg, nil
	case "jsonld":
		pkg, err := ParseJSONLDImport([]byte(content))
		if err != nil {
			return nil, err
		}
		return pkg, nil
	default:
		return nil, fmt.Errorf("不支持的导入格式: %s", format)
	}
}

// PreviewImport computes the step-② preview (不写库).
func (e *Engine) PreviewImport(ctx context.Context, tenantID uint64, domainID, format, content string) (*ImportPreview, error) {
	pkg, err := parseImport(format, content)
	if err != nil {
		return nil, err
	}
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	return e.buildImportPreview(ctx, tenantID, d, pkg), nil
}

func (e *Engine) buildImportPreview(ctx context.Context, tenantID uint64, d *Domain, pkg *DomainPackage) *ImportPreview {
	prev := &ImportPreview{Format: "package", DomainName: d.Name, added: map[string]bool{}}
	existing, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
	haveObj := map[string]string{} // lower name → id
	for _, o := range existing {
		haveObj[strings.ToLower(o.Name)] = o.ID
	}
	existingRels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
	haveRel := map[string]bool{}
	for _, r := range existingRels {
		haveRel[strings.ToLower(r.DomainID+"/"+r.Name)] = true
	}
	for _, o := range pkg.Objects {
		if _, ok := haveObj[strings.ToLower(o.Name)]; ok {
			prev.Objects.Skipped++
			prev.Objects.Detail = append(prev.Objects.Detail, "已存在,跳过: "+o.Name)
		} else {
			prev.Objects.New++
			prev.added[strings.ToLower(o.Name)] = true
			prev.Objects.Detail = append(prev.Objects.Detail, "新增: "+o.Name)
		}
	}
	for _, a := range pkg.Attributes {
		if oid, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, a.ObjectID))]; !ok || oid == "" {
			// 挂在新建对象上的属性
			prev.Attributes.New++
			prev.Attributes.Detail = append(prev.Attributes.Detail, "随对象新增: "+a.Name)
		} else {
			prev.Attributes.Skipped++
		}
	}
	for _, r := range pkg.Relations {
		if haveRel[strings.ToLower(d.ID+"/"+r.Name)] {
			prev.Relations.Skipped++
		} else {
			prev.Relations.New++
			prev.Relations.Detail = append(prev.Relations.Detail, "新增: "+r.Name)
		}
	}
	// 行动/指标:与 apply 口径一致,按名查重后再计数(包内重复行也不重复计)
	existAct := map[string]bool{}
	if as, err := e.repo.ListActions(ctx, tenantID, d.ID); err == nil {
		for _, x := range as {
			existAct[strings.ToLower(x.Name)] = true
		}
	}
	existMet := map[string]map[string]bool{} // 已存在对象 → 已有指标名(lower)
	for _, o := range existing {
		names := map[string]bool{}
		if ms, err := e.repo.ListMetrics(ctx, tenantID, o.ID); err == nil {
			for _, x := range ms {
				names[strings.ToLower(x.Name)] = true
			}
		}
		existMet[o.ID] = names
	}
	seenMet := map[string]bool{}
	for _, a := range pkg.Actions {
		if existAct[strings.ToLower(a.Name)] {
			prev.Actions.Skipped++
		} else {
			prev.Actions.New++
		}
	}
	for _, m := range pkg.Metrics {
		oname := strings.ToLower(objNameOf(pkg.Objects, m.ObjectID))
		key := oname + "/" + strings.ToLower(m.Name)
		if seenMet[key] {
			continue
		}
		seenMet[key] = true
		if oid, ok := haveObj[oname]; ok && existMet[oid][strings.ToLower(m.Name)] {
			prev.Metrics.Skipped++
		} else {
			prev.Metrics.New++
		}
	}
	existVocab := map[string]bool{}
	if vs, err := e.repo.ListVocabularies(ctx, tenantID, d.ID); err == nil {
		for _, x := range vs {
			existVocab[strings.ToLower(x.Name)] = true
		}
	}
	for _, v := range pkg.Vocabularies {
		if existVocab[strings.ToLower(v.Vocabulary.Name)] {
			prev.VocabTerms.Skipped += len(v.Terms)
		} else {
			prev.VocabTerms.New += len(v.Terms)
		}
	}
	existCQ := map[string]bool{}
	if cs, err := e.repo.ListCQs(ctx, tenantID, d.ID); err == nil {
		for _, x := range cs {
			existCQ[strings.ToLower(strings.TrimSpace(x.Question))] = true
		}
	}
	for _, c := range pkg.CQs {
		if existCQ[strings.ToLower(strings.TrimSpace(c.Question))] {
			prev.CQs.Skipped++
		} else {
			prev.CQs.New++
		}
	}
	if len(pkg.Shapes) > 0 {
		prev.Notes = append(prev.Notes, fmt.Sprintf("SHACL 约束 %d 条随包导入", len(pkg.Shapes)))
	}
	prev.Notes = append(prev.Notes, "行动的风险登记引用置空(风险登记表为租户内数据),导入永远落入草稿区(origin=import),发布仍走 BLOCKER 门禁")
	return prev
}

// ApplyImport writes the package into the domain's draft area (origin=import).
func (e *Engine) ApplyImport(ctx context.Context, tenantID uint64, userID, domainID, format, content, mode string) (*ImportPreview, error) {
	pkg, err := parseImport(format, content)
	if err != nil {
		return nil, err
	}
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	for _, cq := range pkg.CQs {
		if len(cq.VerificationSpec) > 0 {
			if err := e.cqAuthorizeEditor(ctx, tenantID, userID, domainID); err != nil {
				return nil, err
			}
		}
	}
	prev := e.buildImportPreview(ctx, tenantID, d, pkg)
	if mode == "preview" {
		return prev, nil
	}
	oldToNew := map[string]string{} // 包内对象ID → 新对象ID
	existing, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
	haveObj := map[string]string{} // lower(对象名) → 已存在对象ID(apply 层按名幂等)
	for _, o := range existing {
		haveObj[strings.ToLower(o.Name)] = o.ID
	}
	for _, o := range pkg.Objects {
		name := o.Name
		if _, dup := haveObj[strings.ToLower(name)]; dup {
			continue // 同名已存在:与 preview 的 skipped 口径一致,不重复建
		}
		created := &Object{
			ID: newID(), TenantID: tenantID, DomainID: d.ID, Name: name,
			Alias: o.Alias, ParentID: o.ParentID, SortGroup: o.SortGroup,
			Description: o.Description, Status: ObjectDraft, CreatedBy: userID,
		}
		if err := e.repo.CreateObject(ctx, created); err != nil {
			// 同名已存在 → 跳过(preview 里标 skipped)
			continue
		}
		oldToNew[o.ID] = created.ID
		e.logChange(ctx, tenantID, d.ID, userID, "对象", "新建",
			fmt.Sprintf("导入对象「%s」(origin=import)", name), OriginImport)
	}
	// 属性:跟随对象;已存在对象上的同名属性跳过(幂等),新属性照常追加
	attrCount := 0
	haveAttr := map[string]map[string]bool{} // 对象ID → 已有属性名(lower,按需加载)
	for _, a := range pkg.Attributes {
		oid := oldToNew[a.ObjectID]
		if oid == "" {
			// 对象在包内但被跳过(同名)或跨包引用:按对象名解析
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, a.ObjectID))]; ok {
				oid = id
			}
		}
		if oid == "" {
			continue
		}
		names, ok := haveAttr[oid]
		if !ok {
			names = map[string]bool{}
			if as, err := e.repo.ListAttributes(ctx, tenantID, oid); err == nil {
				for _, x := range as {
					names[strings.ToLower(x.Name)] = true
				}
			}
			haveAttr[oid] = names
		}
		if names[strings.ToLower(a.Name)] {
			continue
		}
		if err := e.repo.CreateAttribute(ctx, &Attribute{
			ID: newID(), TenantID: tenantID, ObjectID: oid, Name: a.Name,
			Type: a.Type, Required: a.Required, Bind: a.Bind, Mask: a.Mask,
			VocabID: "", Note: a.Note, SortOrder: a.SortOrder,
		}); err != nil {
			continue
		}
		names[strings.ToLower(a.Name)] = true
		attrCount++
	}
	relCount := 0
	haveRel := map[string]bool{}
	if rs, err := e.repo.ListRelations(ctx, tenantID, d.ID); err == nil {
		for _, x := range rs {
			haveRel[strings.ToLower(x.Name)] = true
		}
	}
	for _, r := range pkg.Relations {
		from := oldToNew[r.FromObjectID]
		if from == "" {
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, r.FromObjectID))]; ok {
				from = id
			}
		}
		to := oldToNew[r.ToObjectID]
		if to == "" {
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, r.ToObjectID))]; ok {
				to = id
			}
		}
		if from == "" || to == "" {
			continue
		}
		if haveRel[strings.ToLower(r.Name)] {
			continue
		}
		if err := e.repo.CreateRelation(ctx, &Relation{
			ID: newID(), TenantID: tenantID, DomainID: d.ID, Name: r.Name,
			FromObjectID: from, ToObjectID: to, Cardinality: r.Cardinality,
			ViaType: r.ViaType, ViaNote: r.ViaNote, Description: r.Description,
			Status: ObjectDraft, CreatedBy: userID,
		}); err != nil {
			continue
		}
		haveRel[strings.ToLower(r.Name)] = true
		relCount++
		e.logChange(ctx, tenantID, d.ID, userID, "关系", "新建",
			fmt.Sprintf("导入关系「%s」(origin=import)", r.Name), OriginImport)
	}
	metCount := 0
	haveMet := map[string]map[string]bool{} // 对象ID → 已有指标名(lower,按需加载)
	for _, m := range pkg.Metrics {
		oid := oldToNew[m.ObjectID]
		if oid == "" {
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, m.ObjectID))]; ok {
				oid = id
			}
		}
		if oid == "" {
			continue
		}
		names, ok := haveMet[oid]
		if !ok {
			names = map[string]bool{}
			if ms, err := e.repo.ListMetrics(ctx, tenantID, oid); err == nil {
				for _, x := range ms {
					names[strings.ToLower(x.Name)] = true
				}
			}
			haveMet[oid] = names
		}
		if names[strings.ToLower(m.Name)] {
			continue
		}
		if err := e.repo.CreateMetric(ctx, &Metric{
			ID: newID(), TenantID: tenantID, ObjectID: oid, Name: m.Name,
			Expr: m.Expr, Window: m.Window, OwnerName: m.OwnerName,
		}); err != nil {
			continue
		}
		names[strings.ToLower(m.Name)] = true
		metCount++
		e.logChange(ctx, tenantID, d.ID, userID, "指标", "新建",
			fmt.Sprintf("导入指标「%s」(origin=import)", m.Name), OriginImport)
	}
	actCount := 0
	haveAct := map[string]bool{}
	if as, err := e.repo.ListActions(ctx, tenantID, d.ID); err == nil {
		for _, x := range as {
			haveAct[strings.ToLower(x.Name)] = true
		}
	}
	for _, a := range pkg.Actions {
		if haveAct[strings.ToLower(a.Name)] {
			continue
		}
		na := a
		na.ID = newID()
		na.TenantID = tenantID
		na.DomainID = d.ID
		na.TargetObjectID = oldToNew[a.TargetObjectID]
		if na.TargetObjectID == "" {
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, a.TargetObjectID))]; ok {
				na.TargetObjectID = id
			}
		}
		na.Status = ObjectDraft
		na.CreatedBy = userID
		na.LastRunAt = nil
		// 风险登记表是租户内数据,跨环境引用会悬空;导入置空,可在目标环境重新登记关联
		na.RiskTypeID = ""
		ApplyActionImpact(&na)
		if err := e.repo.CreateAction(ctx, &na); err != nil {
			continue
		}
		haveAct[strings.ToLower(a.Name)] = true
		actCount++
		e.logChange(ctx, tenantID, d.ID, userID, "行动", "新建",
			fmt.Sprintf("导入行动「%s」(origin=import)", a.Name), OriginImport)
	}
	shapeCount := 0
	haveShape := map[string]bool{} // 目标对象+约束内容 相同即视为已存在
	if ss, err := e.repo.ListShapes(ctx, tenantID, d.ID); err == nil {
		for _, x := range ss {
			haveShape[x.TargetObjectID+"|"+string(x.Constraints)] = true
		}
	}
	for _, s := range pkg.Shapes {
		tid := oldToNew[s.TargetObjectID]
		if tid == "" {
			if id, ok := haveObj[strings.ToLower(objNameOf(pkg.Objects, s.TargetObjectID))]; ok {
				tid = id
			}
		}
		key := tid + "|" + string(s.Constraints)
		if haveShape[key] {
			continue
		}
		if err := e.repo.CreateShape(ctx, &Shape{
			ID: newID(), TenantID: tenantID, DomainID: d.ID,
			TargetObjectID: tid, Constraints: s.Constraints,
		}); err != nil {
			continue
		}
		haveShape[key] = true
		shapeCount++
	}
	existVocab := map[string]bool{}
	if vs, err := e.repo.ListVocabularies(ctx, tenantID, d.ID); err == nil {
		for _, x := range vs {
			existVocab[strings.ToLower(x.Name)] = true
		}
	}
	existCQ := map[string]bool{}
	if cs, err := e.repo.ListCQs(ctx, tenantID, d.ID); err == nil {
		for _, x := range cs {
			existCQ[strings.ToLower(strings.TrimSpace(x.Question))] = true
		}
	}
	for _, v := range pkg.Vocabularies {
		if existVocab[strings.ToLower(v.Vocabulary.Name)] {
			continue // 同名词表已存在:整表跳过(幂等,与 preview 口径一致)
		}
		labels := make([]string, 0, len(v.Terms))
		for _, t := range v.Terms {
			labels = append(labels, t.Label)
		}
		if _, err := e.CreateVocabulary(ctx, tenantID, userID, &Vocabulary{
			TenantID: tenantID, DomainID: d.ID, Name: v.Vocabulary.Name,
			Purpose: v.Vocabulary.Purpose, CreatedBy: userID,
		}, labels); err != nil {
			logger.Warnf(ctx, "[ontology] import vocabulary %s failed: %v", v.Vocabulary.Name, err)
		}
	}
	for _, c := range pkg.CQs {
		if existCQ[strings.ToLower(strings.TrimSpace(c.Question))] {
			continue
		}
		specRaw, err := e.remapImportedCQSpec(ctx, tenantID, d.ID, pkg, c.VerificationSpec)
		if err != nil {
			return nil, err
		}
		if _, err := e.CreateCQ(ctx, tenantID, userID, &CompetencyQuestion{
			DomainID: d.ID, Question: c.Question, VerificationSpec: specRaw,
			Priority: c.Priority, Category: c.Category, Status: CQUnanswerable,
			Note: c.Note, CreatedBy: userID,
		}); err != nil {
			return nil, err
		}
		existCQ[strings.ToLower(strings.TrimSpace(c.Question))] = true
	}
	e.audit(ctx, tenantID, userID, "domain.import", "domain:"+d.Name,
		map[string]any{"objects": len(oldToNew), "attributes": attrCount, "relations": relCount,
			"metrics": metCount, "actions": actCount, "shapes": shapeCount})
	prev.Objects.New = len(oldToNew)
	prev.Attributes.New = attrCount
	prev.Relations.New = relCount
	prev.Metrics.New = metCount
	prev.Actions.New = actCount
	return prev, nil
}

// remapImportedCQSpec resolves only package-local IDs by the same object and
// attribute names used by the idempotent importer. Never retain foreign IDs.
func (e *Engine) remapImportedCQSpec(ctx context.Context, tenantID uint64, domainID string, pkg *DomainPackage, raw types.JSON) (types.JSON, error) {
	spec, err := parseCQVerificationSpec(raw)
	if err != nil || spec == nil {
		return raw, err
	}
	objects, err := e.repo.ListObjects(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	objectName := objNameOf(pkg.Objects, spec.ObjectID)
	objectID := ""
	for _, o := range objects {
		if strings.EqualFold(o.Name, objectName) {
			if objectID != "" {
				return nil, invalidInput("CQ import object reference is ambiguous")
			}
			objectID = o.ID
		}
	}
	if objectID == "" {
		return nil, invalidInput("CQ import object reference could not be resolved")
	}
	attrs, err := e.repo.ListAttributes(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	remapAttribute := func(oldID string) (string, error) {
		name := ""
		for _, a := range pkg.Attributes {
			if a.ID == oldID && a.ObjectID == spec.ObjectID {
				name = a.Name
			}
		}
		id := ""
		for _, a := range attrs {
			if name != "" && strings.EqualFold(a.Name, name) {
				if id != "" {
					return "", invalidInput("CQ import attribute reference is ambiguous")
				}
				id = a.ID
			}
		}
		if id == "" {
			return "", invalidInput("CQ import attribute reference could not be resolved")
		}
		return id, nil
	}
	for i := range spec.Filters {
		spec.Filters[i].AttributeID, err = remapAttribute(spec.Filters[i].AttributeID)
		if err != nil {
			return nil, err
		}
	}
	for i := range spec.Assertions {
		if spec.Assertions[i].Kind == "column_present" {
			spec.Assertions[i].AttributeID, err = remapAttribute(spec.Assertions[i].AttributeID)
			if err != nil {
				return nil, err
			}
		}
	}
	spec.ObjectID = objectID
	if err := validateCQVerificationSpec(spec, domainID, objects, attrs); err != nil {
		return nil, err
	}
	if spec.Filters == nil {
		spec.Filters = []CQFilter{}
	}
	encoded, err := json.Marshal(spec)
	return types.JSON(encoded), err
}

// ImportNewDomain 一步建域+导入(新环境的域交接入口):先解析包,域名缺省取包内域名,
// 建域后立即 ApplyImport 落草稿区;建域成功而导入部分失败时不回滚,可再走导入向导补导(按名幂等)。
func (e *Engine) ImportNewDomain(ctx context.Context, tenantID uint64, userID, name, description, format, content string) (*Domain, *ImportPreview, error) {
	pkg, err := parseImport(format, content)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = strings.TrimSpace(pkg.Domain.Name)
	}
	if name == "" {
		return nil, nil, fmt.Errorf("包内没有域名,请填写新域名称")
	}
	d, err := e.CreateDomain(ctx, tenantID, userID, &Domain{Name: name, Description: description, Status: StatusDraft})
	if err != nil {
		return nil, nil, fmt.Errorf("创建域失败(同名域可能已存在): %w", err)
	}
	prev, err := e.ApplyImport(ctx, tenantID, userID, d.ID, format, content, "apply")
	if err != nil {
		return d, nil, err
	}
	return d, prev, nil
}

// parseTTLImport extracts our dialect's owl:Class / owl:ObjectProperty /
// owl:DatatypeProperty declarations from a Turtle document (round-trips with
// ProjectTTL exports and accepts hand-authored TTL in the same shape).
func parseTTLImport(content string) (*DomainPackage, error) {
	if !strings.Contains(content, "owl:Class") && !strings.Contains(content, "<http://www.w3.org/2002/07/owl#Class>") {
		return nil, fmt.Errorf("TTL 中没有 owl:Class 声明,不是可导入的本体文档")
	}
	pkg := &DomainPackage{Format: "weknora-ontology-package/1"}
	classes := map[string]*Object{}
	props := []ttlProp{}
	// 逐语句切分(本方言每条语句以 " ." 结尾)
	stmts := splitTTLStatements(content)
	for _, st := range stmts {
		st = strings.TrimSpace(st)
		if st == "" || strings.HasPrefix(st, "@") {
			continue
		}
		subj, pred, rest := cutTTLSubject(st)
		if subj == "" || pred != "a" {
			continue
		}
		local := ttlLocalName(subj)
		// rdf:type 三元组:subj a <type> ; ... → 按类型对象分类
		rf := strings.Fields(rest)
		if len(rf) == 0 {
			continue
		}
		typeIRI := strings.TrimSuffix(rf[0], ";")
		switch {
		case strings.HasSuffix(typeIRI, "Class"):
			label := ttlLabel(rest)
			if label == "" {
				label = local
			}
			classes[local] = &Object{Name: label, Description: ttlComment(rest)}
		case strings.HasSuffix(typeIRI, "ObjectProperty"):
			props = append(props, ttlProp{local: local, kind: "obj", rest: rest})
		case strings.HasSuffix(typeIRI, "DatatypeProperty"):
			props = append(props, ttlProp{local: local, kind: "data", rest: rest})
		}
	}
	if len(classes) == 0 {
		return nil, fmt.Errorf("TTL 中没有可识别的 owl:Class")
	}
	idOf := map[string]string{}
	i := 0
	for local, o := range classes {
		i++
		o.ID = fmt.Sprintf("ttl-obj-%d", i)
		idOf[local] = o.ID
		pkg.Objects = append(pkg.Objects, *o)
	}
	ai := 0
	for _, p := range props {
		label := ttlLabel(p.rest)
		if label == "" {
			label = p.local
		}
		if p.kind == "obj" {
			from := ttlLocalName(ttlTagValue(p.rest, "rdfs:domain"))
			to := ttlLocalName(ttlTagValue(p.rest, "rdfs:range"))
			if idOf[from] == "" || idOf[to] == "" {
				continue
			}
			pkg.Relations = append(pkg.Relations, Relation{
				ID: fmt.Sprintf("ttl-rel-%d", len(pkg.Relations)+1), Name: label,
				FromObjectID: idOf[from], ToObjectID: idOf[to], Status: ObjectDraft,
			})
			continue
		}
		dom := ttlLocalName(ttlTagValue(p.rest, "rdfs:domain"))
		if idOf[dom] == "" {
			continue
		}
		ai++
		attrType := AttrString
		switch rng := ttlTagValue(p.rest, "rdfs:range"); {
		case strings.Contains(rng, "integer"):
			attrType = AttrInteger
		case strings.Contains(rng, "decimal"), strings.Contains(rng, "double"), strings.Contains(rng, "float"):
			attrType = AttrDecimal
		case strings.Contains(rng, "date"):
			attrType = AttrDate
		case strings.Contains(rng, "boolean"):
			attrType = AttrBoolean
		}
		pkg.Attributes = append(pkg.Attributes, Attribute{
			ID: fmt.Sprintf("ttl-attr-%d", ai), ObjectID: idOf[dom], Name: label,
			Type: attrType, SortOrder: ai,
		})
	}
	return pkg, nil
}

type ttlProp struct {
	local string
	kind  string // obj | data
	rest  string
}

// splitTTLStatements splits on " ." at statement ends (本方言无多行嵌套 except sh:property;
// sh:property 块的 "]" 后跟 " ." 仍按同一规则切分,导入只关心 Class/Property 声明).
func splitTTLStatements(content string) []string {
	lines := strings.Split(content, "\n")
	var stmts []string
	var cur strings.Builder
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		cur.WriteString(ln)
		if strings.HasSuffix(trimmed, " .") {
			stmts = append(stmts, strings.TrimSuffix(cur.String(), "."))
			cur.Reset()
		} else {
			cur.WriteString(" ")
		}
	}
	return stmts
}

func cutTTLSubject(stmt string) (subj, pred, rest string) {
	// 形如 "kg:X a owl:Class ; rdfs:label \"...\"" 或多谓词
	fields := strings.SplitN(stmt, " ", 3)
	if len(fields) < 3 {
		return "", "", ""
	}
	return fields[0], fields[1], fields[2]
}

func ttlLocalName(iri string) string {
	iri = strings.TrimSpace(iri)
	if i := strings.LastIndexAny(iri, ":#/"); i >= 0 {
		return iri[i+1:]
	}
	return iri
}

func ttlTagValue(stmt, tag string) string {
	i := strings.Index(stmt, tag+" ")
	if i < 0 {
		return ""
	}
	val := strings.TrimSpace(stmt[i+len(tag)+1:])
	val = strings.TrimSuffix(strings.Fields(val)[0], " ;")
	return val
}

func ttlLabel(stmt string) string {
	return ttlQuoted(stmt, "rdfs:label")
}

func ttlComment(stmt string) string {
	return ttlQuoted(stmt, "rdfs:comment")
}

func ttlQuoted(stmt, tag string) string {
	i := strings.Index(stmt, tag+" ")
	if i < 0 {
		return ""
	}
	rest := stmt[i+len(tag)+1:]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	rest = rest[j+1:]
	k := strings.Index(rest, `"`)
	if k < 0 {
		return ""
	}
	return strings.ReplaceAll(rest[:k], `\"`, `"`)
}

// ---- ⑥ 图谱实例端点(纯本域,§5.4) ----

// GraphNode / GraphEdge 是探索抽屉的纯本域子图载荷。
type GraphNode struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	SortGroup string `json:"sortGroup"` // 层级聚合用:超 60 节点按分组折叠超节点
	AttrCount int    `json:"attrCount"`
	BindCount int    `json:"bindCount"`
}

type GraphEdge struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	FromID      string `json:"fromId"`
	ToID        string `json:"toId"`
	Cardinality string `json:"cardinality"`
	ViaType     string `json:"viaType"`
	Status      string `json:"status"`
}

type DomainGraph struct {
	DomainID string      `json:"domainId"`
	Nodes    []GraphNode `json:"nodes"`
	Edges    []GraphEdge `json:"edges"`
}

// DomainGraph renders the domain-scoped subgraph (跨域一律不进画布).
func (e *Engine) DomainGraph(ctx context.Context, tenantID uint64, domainID string) (*DomainGraph, error) {
	d, err := e.repo.GetDomain(ctx, tenantID, domainID)
	if err != nil {
		return nil, err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	g := &DomainGraph{DomainID: d.ID, Nodes: []GraphNode{}, Edges: []GraphEdge{}}
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		binds := 0
		for _, a := range attrs {
			if a.Bind != "" {
				binds++
			}
		}
		g.Nodes = append(g.Nodes, GraphNode{ID: o.ID, Name: o.Name, Status: o.Status,
			SortGroup: o.SortGroup, AttrCount: len(attrs), BindCount: binds})
	}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	for _, r := range rels {
		g.Edges = append(g.Edges, GraphEdge{ID: r.ID, Name: r.Name, FromID: r.FromObjectID,
			ToID: r.ToObjectID, Cardinality: r.Cardinality, ViaType: r.ViaType, Status: r.Status})
	}
	return g, nil
}

// LiveSample is the entity-detail second pane: live business data pushed down
// to the source connection (实体详情两段式:知识属性 + 实时业务数据).
type LiveSample struct {
	Source  string           `json:"source"`
	SQL     string           `json:"sql"`
	Columns []string         `json:"columns"`
	Rows    []map[string]any `json:"rows"`
	Limited bool             `json:"limited"`
}

// ObjectLiveSample groups the object's bound attributes by connection.table and
// reads up to 10 rows of the bound columns (read-only, whitelisted identifiers).
func (e *Engine) ObjectLiveSample(ctx context.Context, tenantID uint64, objectID string, limit int) (*LiveSample, error) {
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
	// 取第一个非空绑定确定 连接.表
	connName, table := "", ""
	var cols []string
	var groupAttrs []Attribute
	for _, a := range attrs {
		if a.Bind == "" {
			continue
		}
		parts := strings.SplitN(a.Bind, ".", 3)
		if len(parts) != 3 {
			continue
		}
		if connName == "" {
			connName, table = parts[0], parts[1]
		}
		if parts[0] == connName && parts[1] == table {
			cols = append(cols, parts[2])
			groupAttrs = append(groupAttrs, a)
		}
	}
	if connName == "" {
		return nil, fmt.Errorf("对象「%s」还没有物理绑定,无法下推取数", o.Name)
	}
	conn, err := e.repo.GetConnectionByName(ctx, tenantID, connName)
	if err != nil {
		return nil, fmt.Errorf("绑定引用的连接「%s」不存在", connName)
	}
	if conn.Kind == ConnKindKB {
		res, err := e.KBDocumentQuery(ctx, tenantID, conn, groupAttrs, nil, limit)
		if err != nil {
			return nil, err
		}
		return &LiveSample{Source: res.Source, SQL: res.SQL, Columns: res.Columns, Rows: res.Rows, Limited: true}, nil
	}
	if conn.Kind != ConnKindDB {
		return nil, fmt.Errorf("连接「%s」类型(%s)暂不支持数据下推预览", connName, conn.Kind)
	}
	decrypted, err := decryptSecret(e.cfg.SecretKey, conn.PasswordEnc)
	if err != nil {
		return nil, fmt.Errorf("凭据解密失败: %w", err)
	}
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	cfg := &dbinspector.ConnectionConfig{Host: conn.Host, Port: conn.Port, Database: conn.Database,
		Username: conn.Username, Password: decrypted}
	db, closer, err := dbinspector.OpenForQuery(ctx, conn.DBType, cfg)
	if err != nil {
		return nil, err
	}
	defer closer()
	sel := make([]string, 0, len(cols))
	for _, c := range cols {
		sel = append(sel, dbinspector.QuoteIdent(c))
	}
	sqlText := fmt.Sprintf("SELECT %s FROM %s LIMIT %d", strings.Join(sel, ", "), dbinspector.QuoteIdent(table), limit)
	rows := []map[string]any{}
	if err := db.WithContext(ctx).Raw(sqlText).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("下推查询失败: %w", err)
	}
	newMaskedAttrPlan(groupAttrs).maskRows(rows)
	return &LiveSample{Source: fmt.Sprintf("%s · %s.%s · 只读下推", connName, conn.Database, table),
		SQL: sqlText, Columns: cols, Rows: rows, Limited: len(rows) >= limit}, nil
}

// ---- ⑦ 提案评论 + 角色主体 ----

// ProposalComment is one review comment on a proposal (提案评论,§5.3.2).
type ProposalComment struct {
	ID         string    `json:"id"`
	TenantID   uint64    `gorm:"index" json:"tenantId"`
	ProposalID string    `gorm:"type:varchar(36);index" json:"proposalId"`
	UserID     string    `gorm:"type:varchar(64)" json:"userId"`
	UserName   string    `gorm:"type:varchar(128)" json:"userName"`
	Content    string    `gorm:"type:text" json:"content"`
	CreatedAt  time.Time `json:"createdAt"`
}

// TableName 显式表名。
func (ProposalComment) TableName() string { return "ontology_proposal_comments" }

const AuditProposalComment = "proposal.comment"

func (r *Repository) ListProposalComments(ctx context.Context, tenantID uint64, proposalID string) ([]ProposalComment, error) {
	return listT[ProposalComment](r, ctx, tenantID, "created_at ASC", func(q *gorm.DB) *gorm.DB {
		return q.Where("proposal_id = ?", proposalID)
	})
}

func (r *Repository) CreateProposalComment(ctx context.Context, c *ProposalComment) error {
	return r.create(ctx, c)
}

// AddProposalComment appends a review comment.
func (e *Engine) AddProposalComment(ctx context.Context, tenantID uint64, userID, proposalID, content string) (*ProposalComment, error) {
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("评论内容不能为空")
	}
	if _, err := e.repo.GetProposal(ctx, tenantID, proposalID); err != nil {
		return nil, err
	}
	c := &ProposalComment{ID: newID(), TenantID: tenantID, ProposalID: proposalID,
		UserID: userID, Content: strings.TrimSpace(content), CreatedAt: time.Now()}
	if err := e.repo.CreateProposalComment(ctx, c); err != nil {
		return nil, err
	}
	e.audit(ctx, tenantID, userID, AuditProposalComment, "proposal:"+proposalID, nil)
	return c, nil
}

// domainRoleFor computes the effective domain role, now honouring role-subject
// grants (主体=平台角色 owner/admin/contributor/viewer) in addition to user grants.
func (e *Engine) domainRoleFor(ctx context.Context, tenantID uint64, userID string, isAdmin bool, domainID string) (string, error) {
	if isAdmin {
		return "admin", nil
	}
	grants, err := e.repo.ListGrants(ctx, tenantID, domainID)
	if err != nil {
		return "", err
	}
	platformRole := string(types.TenantRoleFromContext(ctx))
	role := ""
	for _, g := range grants {
		switch g.SubjectType {
		case SubjectUser:
			if g.SubjectID == userID {
				role = bestRole(role, g.Role)
			}
		case SubjectRole:
			if platformRole != "" && (g.SubjectID == platformRole ||
				(g.SubjectID == "owner" && platformRole == "owner")) {
				role = bestRole(role, g.Role)
			}
		}
	}
	return role, nil
}

// ---- ⑧ KB 文档抽取候选 ----

// extractKeywords splits a Chinese/English mixed title into candidate keywords:
// ASCII words + CJK bigrams grouped by punctuation.
var asciiWordRe = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9_]{1,}`)

func extractKeywords(title string) []string {
	var out []string
	for _, w := range asciiWordRe.FindAllString(strings.ToLower(title), -1) {
		out = append(out, w)
	}
	var cjk []rune
	flush := func() {
		for i := 0; i+1 < len(cjk); i++ {
			out = append(out, string(cjk[i:i+2]))
		}
		cjk = nil
	}
	for _, r := range title {
		if unicode.Is(unicode.Han, r) {
			cjk = append(cjk, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// GraphPath answers the drawer's two-point trace restricted to the domain
// subgraph (两点路径追踪,限本域;不连通即拒绝)。BFS over domain relations.
func (e *Engine) GraphPath(ctx context.Context, tenantID uint64, domainID, fromID, toID string) ([]GraphNode, error) {
	if _, err := e.repo.GetDomain(ctx, tenantID, domainID); err != nil {
		return nil, err
	}
	objs, _ := e.repo.ListObjects(ctx, tenantID, domainID)
	meta := map[string]GraphNode{}
	adj := map[string][]string{}
	rels, _ := e.repo.ListRelations(ctx, tenantID, domainID)
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		binds := 0
		for _, a := range attrs {
			if a.Bind != "" {
				binds++
			}
		}
		meta[o.ID] = GraphNode{ID: o.ID, Name: o.Name, Status: o.Status, AttrCount: len(attrs), BindCount: binds}
	}
	for _, r := range rels {
		adj[r.FromObjectID] = append(adj[r.FromObjectID], r.ToObjectID)
		// 无向追踪:设计原型允许反向找路
		adj[r.ToObjectID] = append(adj[r.ToObjectID], r.FromObjectID)
	}
	if _, ok := meta[fromID]; !ok {
		return nil, fmt.Errorf("起点不在本域")
	}
	if _, ok := meta[toID]; !ok {
		return nil, fmt.Errorf("终点不在本域")
	}
	prev := map[string]string{fromID: ""}
	queue := []string{fromID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == toID {
			break
		}
		for _, next := range adj[cur] {
			if _, seen := prev[next]; !seen {
				prev[next] = cur
				queue = append(queue, next)
			}
		}
	}
	if _, ok := prev[toID]; !ok {
		return []GraphNode{}, nil // 不连通 → 空路径(前端显示「不连通」)
	}
	var rev []GraphNode
	for cur := toID; cur != ""; cur = prev[cur] {
		rev = append(rev, meta[cur])
		if cur == fromID {
			break
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, nil
}

// ---- 治理审计 §5.6(v1.6 交互补全):分级校验报告/可见性矩阵/决策链/缺口采纳 ----

// ViolationRow is one SHACL-report row (级别/概念.属性/约束类型/说明/操作)。
type ViolationRow struct {
	Level    string `json:"level"` // BLOCKER | 警告 | 提示
	DomainID string `json:"domainId"`
	Domain   string `json:"domain"`
	Target   string `json:"target"` // 概念.属性
	Kind     string `json:"kind"`   // 约束类型 minCount/unique/pattern/…
	Detail   string `json:"detail"`
	Action   string `json:"action"` // fix | merge | mask | later | advice
	GoTo     string `json:"goTo"`   // objects|relations|shapes|align|mask
	ObjectID string `json:"objectId,omitempty"`
	AttrID   string `json:"attrId,omitempty"`
}

// PublishBlock is one publish-gate record (发布拦截记录)。
type PublishBlock struct {
	At     time.Time `json:"at"`
	Passed bool      `json:"passed"`
	Title  string    `json:"title"`
	Sub    string    `json:"sub"`
}

// ValidationReport is the gv1 tab payload.
type ValidationReport struct {
	Blockers  int            `json:"blockers"`
	Warnings  int            `json:"warnings"`
	Hints     int            `json:"hints"`
	CheckedAt *time.Time     `json:"checkedAt"`
	Rows      []ViolationRow `json:"rows"`
	Publishes []PublishBlock `json:"publishes"`
}

// hintKind 给提示级启发式一个约束类型名。
func hintKind(name, attrType string) (string, string) {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "描述") || strings.Contains(lower, "备注") || strings.Contains(lower, "说明") ||
		strings.Contains(lower, "remark") || strings.Contains(lower, "desc") || strings.Contains(lower, "note") ||
		strings.Contains(lower, "content") || strings.Contains(lower, "text"):
		return "maxCount", "长文本属性建议挂载知识库而非直接绑定"
	case strings.Contains(lower, "名称") || strings.Contains(lower, "编码") || strings.Contains(lower, "编号") ||
		strings.Contains(lower, "name") || strings.Contains(lower, "code") || strings.Contains(lower, "no"):
		return "minLength", "建议增加 minLength=2 约束拦截脏数据"
	default:
		return "", ""
	}
}

// ValidationReport 分级校验:BLOCKER=发布门禁;警告=疑似敏感未脱敏;提示=建模建议。
func (e *Engine) ValidationReport(ctx context.Context, tenantID uint64) (*ValidationReport, error) {
	rep := &ValidationReport{Rows: []ViolationRow{}, Publishes: []PublishBlock{}}
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	domName := map[string]string{}
	for _, d := range domains {
		domName[d.ID] = d.Name
	}
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		attrs := map[string][]Attribute{}
		for _, o := range objs {
			attrs[o.ID], _ = e.repo.ListAttributes(ctx, tenantID, o.ID)
		}
		rels, _ := e.repo.ListRelations(ctx, tenantID, d.ID)
		// BLOCKER:发布门禁同源
		for _, b := range ComputeBlockers(objs, attrs, rels) {
			target := b.Name
			if b.Section == "对象" {
				target = b.Name
			}
			rep.Rows = append(rep.Rows, ViolationRow{Level: "BLOCKER", DomainID: d.ID, Domain: d.Name,
				Target: target, Kind: map[string]string{"对象": "minCount", "关系": "viaPath"}[b.Section],
				Detail: b.Reason, Action: "fix", GoTo: "shapes", ObjectID: b.ID})
		}
		for _, o := range objs {
			for _, a := range attrs[o.ID] {
				if level, reason := matchPII(a.Name, a.Note, a.Bind); level != "" && a.Mask == MaskNone {
					rep.Rows = append(rep.Rows, ViolationRow{Level: "警告", DomainID: d.ID, Domain: d.Name,
						Target: o.Name + "." + a.Name, Kind: "pattern",
						Detail: reason + " · 问数出口将按明文返回,建议设置" + map[string]string{MaskMask: "掩码", MaskHash: "哈希"}[level],
						Action: "mask", GoTo: "mask", ObjectID: o.ID, AttrID: a.ID})
				}
				if kind, text := hintKind(a.Name, a.Type); kind != "" {
					rep.Rows = append(rep.Rows, ViolationRow{Level: "提示", DomainID: d.ID, Domain: d.Name,
						Target: o.Name + "." + a.Name, Kind: kind, Detail: text, Action: "advice"})
				}
			}
		}
	}
	for _, r := range rep.Rows {
		switch r.Level {
		case "BLOCKER":
			rep.Blockers++
		case "警告":
			rep.Warnings++
		case "提示":
			rep.Hints++
		}
	}
	// 发布拦截/放行记录(审计流)
	audits, _ := e.repo.ListAudits(ctx, tenantID, 200)
	for _, a := range audits {
		var det map[string]any
		_ = json.Unmarshal(a.Detail, &det)
		switch a.Action {
		case AuditPublishBlocked:
			nBlockers, _ := det["blockers"].(float64)
			rep.Publishes = append(rep.Publishes, PublishBlock{At: a.CreatedAt, Passed: false,
				Title: "发布预检被拦截 " + a.Target,
				Sub:   fmt.Sprintf("%s · BLOCKER ×%d · %s", a.CreatedAt.Format("01-02 15:04"), int(nBlockers), a.UserID)})
		case AuditVersionPublish:
			rep.Publishes = append(rep.Publishes, PublishBlock{At: a.CreatedAt, Passed: true,
				Title: "发布放行 " + a.Target,
				Sub:   fmt.Sprintf("%s · 发布门禁通过 · %s", a.CreatedAt.Format("01-02 15:04"), a.UserID)})
		}
		if len(rep.Publishes) >= 8 {
			break
		}
	}
	now := time.Now()
	rep.CheckedAt = &now
	return rep, nil
}

// VisibilityRow 字段可见性矩阵一行(BFF 出口统一执行的展示层推导)。
type VisibilityRow struct {
	Domain  string `json:"domain"`
	Object  string `json:"object"`
	Admin   string `json:"admin"`
	Biz     string `json:"biz"`
	Agent   string `json:"agent"`
	MaskedN int    `json:"maskedN"`
}

// VisibilityMatrix 概念 × 主体(管理员/业务用户/智能体):有脱敏属性即「脱敏后」,否则本租户。
func (e *Engine) VisibilityMatrix(ctx context.Context, tenantID uint64) ([]VisibilityRow, error) {
	domains, _ := e.repo.ListDomains(ctx, tenantID)
	domName := map[string]string{}
	for _, d := range domains {
		domName[d.ID] = d.Name
	}
	objs, _ := listT[Object](e.repo, ctx, tenantID, "")
	out := []VisibilityRow{}
	for _, o := range objs {
		attrs, _ := e.repo.ListAttributes(ctx, tenantID, o.ID)
		masked := 0
		for _, a := range attrs {
			if a.Mask != MaskNone {
				masked++
			}
		}
		biz := "本租户"
		agent := "本租户"
		if masked > 0 {
			biz = "脱敏后"
			agent = "脱敏后"
		}
		out = append(out, VisibilityRow{Domain: domName[o.DomainID], Object: o.Name,
			Admin: "全量", Biz: biz, Agent: agent, MaskedN: masked})
	}
	return out, nil
}

// DecisionRow 决策链回放列表行(来自 kg.query / 版本发布审计)。
type DecisionRow struct {
	ID     string     `json:"id"`
	At     time.Time  `json:"at"`
	Kind   string     `json:"kind"` // 问数 | 行动 | 发布
	Title  string     `json:"title"`
	Sub    string     `json:"sub"`
	Detail types.JSON `json:"detail"`
}

// Decisions lists replayable decisions (record_decision 的平台侧账本)。
func (e *Engine) Decisions(ctx context.Context, tenantID uint64) ([]DecisionRow, error) {
	audits, _ := e.repo.ListAudits(ctx, tenantID, 300)
	out := []DecisionRow{}
	for _, a := range audits {
		var det map[string]any
		_ = json.Unmarshal(a.Detail, &det)
		switch a.Action {
		case "kg.query":
			tool, _ := det["tool"].(string)
			rows, _ := det["rows"].(float64)
			sub := fmt.Sprintf("%s · %s", a.CreatedAt.Format("01-02 15:04"), tool)
			if tool == "kg_query_sql" || tool == "live_sample" {
				sub += " · SQL 下推(白名单)"
			} else {
				sub += " · 图查询"
			}
			if rows > 0 {
				sub += fmt.Sprintf(" · %d 行", int(rows))
			}
			out = append(out, DecisionRow{ID: a.ID, At: a.CreatedAt, Kind: "问数",
				Title: toolLabel(tool) + " " + strings.TrimPrefix(a.Target, "tool:"), Sub: sub, Detail: a.Detail})
		case "kg.action":
			run, _ := det["run"].(string)
			sub := fmt.Sprintf("%s · 执行 · %s", a.CreatedAt.Format("01-02 15:04"), run)
			if hs, _ := det["httpStatus"].(float64); hs > 0 {
				sub += fmt.Sprintf(" · HTTP %d", int(hs))
			}
			out = append(out, DecisionRow{ID: a.ID, At: a.CreatedAt, Kind: "行动",
				Title: strings.TrimPrefix(a.Target, "action:"), Sub: sub, Detail: a.Detail})
		case AuditVersionPublish:
			out = append(out, DecisionRow{ID: a.ID, At: a.CreatedAt, Kind: "发布",
				Title: "本体发布 " + a.Target,
				Sub:   fmt.Sprintf("%s · 发布门禁通过 · 已投影引擎", a.CreatedAt.Format("01-02 15:04")), Detail: a.Detail})
		}
		if len(out) >= 30 {
			break
		}
	}
	return out, nil
}

func toolLabel(tool string) string {
	switch tool {
	case "kg_query_sql":
		return "问数:"
	case "kg_search":
		return "检索:"
	case "kg_trace_path":
		return "路径:"
	case "live_sample":
		return "下推:"
	}
	return "问数:"
}

// DecisionReplay renders the six-stage replay + PROV-O projection from one
// audit record (决策链回放弹层;内容全部来自真实审计,确定性生成)。
func (e *Engine) DecisionReplay(ctx context.Context, tenantID uint64, auditID string) (map[string]any, error) {
	var a AuditLog
	if err := e.repo.DB().WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, auditID).First(&a).Error; err != nil {
		return nil, ErrNotFound
	}
	var det map[string]any
	_ = json.Unmarshal(a.Detail, &det)
	tool, _ := det["tool"].(string)
	rowsF, _ := det["rows"].(float64)
	rows := int(rowsF)
	summary, _ := det["summary"].(string)
	sqlText, _ := det["sql"].(string)
	var stages [][2]string
	who := a.UserID
	if who == "" {
		who = "系统"
	}
	switch a.Action {
	case "kg.query":
		ask := "工具调用 · " + toolLabel(tool)
		if summary != "" {
			ask = summary + " · " + who
		} else {
			ask += " · " + who
		}
		stages = [][2]string{
			{"请求", ask + " · " + a.CreatedAt.Format("2006-01-02 15:04:05")},
			{"意图识别", "category=question_answer · 工具=" + tool + " · 域授权裁剪后可见范围"},
			{"本体映射", "仅使用已发布本体元素(快照) · 未发布概念不参与"},
			{"路由决策", routeText(tool)},
			{"安全执行", safetyText(tool, sqlText)},
			{"结果", fmt.Sprintf("%d 行 · 审计 %s", rows, a.ID[:8])},
		}
	default:
		stages = [][2]string{
			{"请求", "本体发布 · " + who + " · " + a.CreatedAt.Format("2006-01-02 15:04:05")},
			{"意图识别", "category=publish · 发布门禁"},
			{"前置校验", "SHACL 双检:BLOCKER 一票否决 · 存量数据兼容性验证"},
			{"执行", "草稿 → 已发布 · 不可变快照落库 · 变更集置为已发布"},
			{"结果", "引擎投影完成 · 审计已记录本条"},
		}
	}
	prov := provProjection(a, tool, rows)
	return map[string]any{
		"id": a.ID, "title": decisionTitle(a, tool), "stages": stages, "prov": prov,
	}, nil
}

func decisionTitle(a AuditLog, tool string) string {
	if a.Action == AuditVersionPublish {
		return "决策链回放 · 本体发布 " + a.Target
	}
	return "决策链回放 · " + toolLabel(tool) + " " + a.Target
}

func routeText(tool string) string {
	switch tool {
	case "kg_query_sql", "live_sample":
		return "SQL 下推 → 绑定连接(只读) · 知识库挂载走元数据白名单"
	case "kg_search":
		return "图检索 → 已发布本体元素(对象/属性/关系)"
	case "kg_trace_path":
		return "图查询 → 已发布关系 BFS(≤6 跳)"
	}
	return "SQL 下推 → 绑定连接"
}

func safetyText(tool, sqlText string) string {
	base := "只读账号 · 列白名单(仅绑定列) · 行级租户过滤 · 强制 LIMIT"
	if sqlText != "" {
		base += " · " + sqlText
	} else if tool == "kg_query_sql" || tool == "live_sample" {
		base += " · 平台合成 SELECT(模型不给自由 SQL)"
	}
	return base
}

// provProjection renders a deterministic, engine-parseable PROV-O Turtle
// snippet from one audit record. It is a projection, not a stored provenance
// graph: every call rebuilds the same statements from the audit row.
func provProjection(a AuditLog, tool string, rows int) string {
	var b strings.Builder
	b.WriteString("@prefix kg: <http://weknora.dev/kg#> .\n")
	b.WriteString("@prefix prov: <http://www.w3.org/ns/prov#> .\n")
	b.WriteString("@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .\n")
	b.WriteString("@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .\n\n")

	id := sanitizeIRIFrag(shortAuditID(a.ID))
	activity := "kg:activity-" + id
	result := "kg:entity-result-" + id
	agent := "kg:agent-weknora"

	sourceFrag, sourceLabel := "ontology-draft", "本体草稿快照"
	switch {
	case a.Action == AuditVersionPublish:
		// 发布活动的输入是草稿快照,输出是下面的 result 实体。
	case tool != "":
		sourceFrag, sourceLabel = "tool-"+tool, "工具:"+tool
	case a.Target != "":
		sourceFrag, sourceLabel = a.Target, a.Target
	}
	source := "kg:entity-source-" + sanitizeIRIFrag(sourceFrag)

	toolAgent := ""
	if tool != "" {
		toolAgent = "kg:agent-tool-" + sanitizeIRIFrag(tool)
	}
	user := ""
	if a.UserID != "" {
		user = "kg:agent-user-" + sanitizeIRIFrag(a.UserID)
	}
	agents := []string{agent}
	if toolAgent != "" {
		agents = append(agents, toolAgent)
	}
	if user != "" {
		agents = append(agents, user)
	}
	attributed := []string{agent}
	if user != "" {
		attributed = append(attributed, user)
	}
	stamp := a.CreatedAt.Format(time.RFC3339)

	b.WriteString(fmt.Sprintf("%s a prov:Activity ;\n", activity))
	b.WriteString(fmt.Sprintf("  prov:used %s ;\n", source))
	b.WriteString(fmt.Sprintf("  prov:wasAssociatedWith %s ;\n", strings.Join(agents, ", ")))
	b.WriteString(fmt.Sprintf("  prov:generated %s ;\n", result))
	b.WriteString(fmt.Sprintf("  prov:endedAtTime \"%s\"^^xsd:dateTime .\n\n", stamp))

	b.WriteString(fmt.Sprintf("%s a prov:Entity ;\n", source))
	b.WriteString(fmt.Sprintf("  rdfs:label %s .\n\n", ttlLit(sourceLabel)))

	b.WriteString(fmt.Sprintf("%s a prov:Entity ;\n", result))
	b.WriteString(fmt.Sprintf("  prov:wasGeneratedBy %s ;\n", activity))
	b.WriteString(fmt.Sprintf("  prov:wasAttributedTo %s ;\n", strings.Join(attributed, ", ")))
	b.WriteString(fmt.Sprintf("  prov:generatedAtTime \"%s\"^^xsd:dateTime", stamp))
	if rows > 0 {
		b.WriteString(fmt.Sprintf(" ;\n  kg:rowCount \"%d\"^^xsd:integer", rows))
	}
	if a.Action == AuditVersionPublish {
		b.WriteString(" ;\n  kg:operation \"version.publish\"")
	}
	b.WriteString(" .\n\n")

	b.WriteString(fmt.Sprintf("%s a prov:SoftwareAgent ;\n  rdfs:label %s .\n", agent, ttlLit("WeKnora KG")))
	if toolAgent != "" {
		b.WriteString(fmt.Sprintf("%s a prov:SoftwareAgent ;\n  rdfs:label %s .\n", toolAgent, ttlLit("工具:"+tool)))
	}
	if user != "" {
		b.WriteString(fmt.Sprintf("%s a prov:Person ;\n  rdfs:label %s .\n", user, ttlLit(a.UserID)))
	}
	return b.String()
}

// shortAuditID 取审计 ID 前缀;旧数据/测试可能给短 ID,避免切片越界。
func shortAuditID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "unknown"
	}
	return id
}

// sanitizeIRIFrag 生成合法的 Turtle 前缀本地名(PN_LOCAL):
// 保留 Unicode 字母/数字/下划线/连字符,其余替换为连字符;首尾的点/连字符
// 不能出现在本地名边界上,空值回退 unknown。
func sanitizeIRIFrag(s string) string {
	out := strings.Map(func(r rune) rune {
		if iriRuneAllowed(r) || r == '.' {
			return r
		}
		return '-'
	}, s)
	out = strings.Trim(out, ".-")
	if out == "" {
		return "unknown"
	}
	return out
}

// AdoptGapInput 缺口采纳:预填建概念(对象)+建议属性,落草稿区走提案流。
type AdoptGapInput struct {
	DomainID   string   `json:"domainId"`
	Title      string   `json:"title"`
	Attributes []string `json:"attributes"`
}

// AdoptGap 采纳知识缺口:创建草稿对象与建议属性(origin=manual,审计 gap.adopt)。
func (e *Engine) AdoptGap(ctx context.Context, tenantID uint64, userID string, in *AdoptGapInput) (*Object, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("概念名称不能为空")
	}
	if _, err := e.repo.GetDomain(ctx, tenantID, in.DomainID); err != nil {
		return nil, fmt.Errorf("请选择归属域")
	}
	o, err := e.CreateObject(ctx, tenantID, userID, &Object{
		DomainID: in.DomainID, Name: strings.TrimSpace(in.Title),
		Description: "来自知识缺口采纳", Status: ObjectDraft,
	})
	if err != nil {
		return nil, err
	}
	for i, name := range in.Attributes {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, err := e.CreateAttribute(ctx, tenantID, userID, &Attribute{
			ObjectID: o.ID, Name: name, Type: AttrString, SortOrder: i, Note: "缺口采纳建议属性",
		}); err != nil {
			logger.Warnf(ctx, "[ontology] adopt-gap attribute %s failed: %v", name, err)
		}
	}
	e.audit(ctx, tenantID, userID, "gap.adopt", "object:"+o.Name,
		map[string]any{"domain": in.DomainID, "attrs": len(in.Attributes)})
	return o, nil
}

// ---- 概念对齐建议(§5.6 对齐与合并右栏):引擎优先,离线/空回退到内置标准词表 ----

// AlignmentSuggestion maps a local concept to a standard ontology class.
type AlignmentSuggestion struct {
	ObjectID    string  `json:"objectId"`
	ObjectName  string  `json:"objectName"`
	DomainID    string  `json:"domainId"`
	DomainName  string  `json:"domainName"`
	TargetIRI   string  `json:"targetIRI"`
	TargetLabel string  `json:"targetLabel"`
	Similarity  float64 `json:"similarity"`
	Note        string  `json:"note"`
	Source      string  `json:"source"` // engine | builtin
}

// builtinAlignments 是内置标准本体词表(schema.org):引擎 suggest-alignments 对
// 无状态投影返回空时的确定性回退,词面匹配可复核、不写任何数据,采纳落草稿区。
var builtinAlignments = []struct {
	iri, label string
	keys       []string
	sim        float64
}{
	{"https://schema.org/Person", "schema.org:Person", []string{"客户", "顾客", "用户", "联系人", "员工", "人员"}, 0.87},
	{"https://schema.org/Organization", "schema.org:Organization", []string{"公司", "企业", "组织", "供应商", "部门"}, 0.85},
	{"https://schema.org/Product", "schema.org:Product", []string{"商品", "产品", "货品", "物料"}, 0.87},
	{"https://schema.org/Order", "schema.org:Order", []string{"订单", "采购单", "销售单"}, 0.90},
	{"https://schema.org/Store", "schema.org:Store", []string{"门店", "仓库", "网点"}, 0.82},
	{"https://schema.org/Invoice", "schema.org:Invoice", []string{"发票", "收据", "回款", "账单"}, 0.80},
	{"https://schema.org/Contract", "schema.org:Contract", []string{"合同", "协议"}, 0.84},
	{"https://schema.org/Task", "schema.org:Task", []string{"工单", "任务", "跟进", "待办"}, 0.83},
	{"https://schema.org/Place", "schema.org:Place", []string{"地址", "地点", "区域"}, 0.75},
}

// AlignmentSuggestions lists per-object standard-class alignment suggestions.
// 引擎在线且返回非空时透传引擎结果;否则按内置词表做词面匹配(名称/别名)。
func (e *Engine) AlignmentSuggestions(ctx context.Context, tenantID uint64) ([]AlignmentSuggestion, error) {
	domains, err := e.repo.ListDomains(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var out []AlignmentSuggestion
	for _, d := range domains {
		objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
		for i := range objs {
			o := &objs[i]
			sug := e.builtinSuggestionFor(o, &d)
			if sug != nil {
				out = append(out, *sug)
			}
		}
	}
	// 引擎优先:结果逐行校验(objectName/targetIRI 非空)后采信;投影后引擎可能
	// 返回全空字段行,过滤后为空则回退内置词表(引擎结果与内置不混排,口径单一)
	if e.ec != nil {
		names := make([]string, 0, len(out)+8)
		for _, d := range domains {
			objs, _ := e.repo.ListObjects(ctx, tenantID, d.ID)
			for i := range objs {
				names = append(names, objs[i].Name)
			}
		}
		var engineOut []AlignmentSuggestion
		// 契约(2026-10-10 校准):引擎按 source_ontology_uri 自己匹配标准词表,
		// 传 {"classes":[...]} 是无效调用(引擎返回空,一直误落 builtin)。
		if err := e.ec.do(ctx, http.MethodPost, "/api/ontology/suggest-alignments",
			map[string]any{"source_ontology_uri": EngineOntologyIRI, "threshold": 0.55, "limit": 20}, &engineOut); err == nil {
			valid := make([]AlignmentSuggestion, 0, len(engineOut))
			for _, sg := range engineOut {
				if strings.TrimSpace(sg.ObjectName) != "" && strings.TrimSpace(sg.TargetIRI) != "" {
					valid = append(valid, sg)
				}
			}
			if len(valid) > 0 {
				return valid, nil
			}
		}
	}
	return out, nil
}

func (e *Engine) builtinSuggestionFor(o *Object, d *Domain) *AlignmentSuggestion {
	match := func(text string, keys []string) bool {
		if len([]rune(strings.TrimSpace(text))) < 2 {
			return false
		}
		for _, k := range keys {
			if strings.Contains(text, k) || strings.Contains(k, text) {
				return true
			}
		}
		return false
	}
	for _, ba := range builtinAlignments {
		if match(o.Name, ba.keys) || match(o.Alias, ba.keys) {
			return &AlignmentSuggestion{
				ObjectID: o.ID, ObjectName: o.Name, DomainID: d.ID, DomainName: d.Name,
				TargetIRI: ba.iri, TargetLabel: ba.label, Similarity: ba.sim,
				Note:   "采纳后在本体说明建立 owl:equivalentClass 对齐 · 便于复用标准词表",
				Source: "builtin",
			}
		}
	}
	return nil
}

// AdoptAlignment records a reviewable workspace note, not an OWL axiom or
// engine registry mutation. Repeated adoption of the same IRI is idempotent.
func (e *Engine) AdoptAlignment(ctx context.Context, tenantID uint64, userID, objectID, targetIRI string) (*Object, error) {
	o, err := e.repo.GetObject(ctx, tenantID, objectID)
	if err != nil {
		return nil, err
	}
	note := "对齐建议（仅说明，非等价公理） " + targetIRI
	if strings.Contains(o.Description, targetIRI) {
		return o, nil
	}
	desc := o.Description
	if desc == "" {
		desc = note
	} else {
		desc = desc + "；" + note
	}
	if err := e.repo.DB().WithContext(ctx).Model(&Object{}).Where("id = ? AND tenant_id = ?", o.ID, tenantID).
		Update("description", desc).Error; err != nil {
		return nil, err
	}
	e.logChange(ctx, tenantID, o.DomainID, userID, "对象", "修改",
		o.Name+" 对齐标准本体 "+targetIRI, "manual")
	e.audit(ctx, tenantID, userID, AuditObjectUpdate, "object:"+o.Name,
		map[string]any{"align": targetIRI})
	o.Description = desc
	return o, nil
}

// VersionSnapshot loads one version's immutable snapshot for download.
func (e *Engine) VersionSnapshot(ctx context.Context, tenantID uint64, versionID string) (*Version, error) {
	v, err := e.repo.GetVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if len(v.Snapshot) == 0 {
		return nil, fmt.Errorf("该版本没有快照数据")
	}
	return v, nil
}

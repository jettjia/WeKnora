package ontology

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBestRole(t *testing.T) {
	cases := []struct {
		cur, cand, want string
	}{
		{GrantViewer, GrantEditor, GrantEditor},
		{GrantEditor, GrantViewer, GrantEditor},
		{GrantEditor, GrantOwner, GrantOwner},
		{GrantOwner, GrantViewer, GrantOwner},
		{"", GrantViewer, GrantViewer},
		{GrantViewer, "admin", "admin"},
		{"admin", GrantOwner, "admin"},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := bestRole(tc.cur, tc.cand); got != tc.want {
			t.Fatalf("bestRole(%q, %q) = %q, want %q", tc.cur, tc.cand, got, tc.want)
		}
	}
}

func TestCanEditDomain(t *testing.T) {
	eng, _ := newTestEngine(t)

	// 可编辑角色
	for _, role := range []string{"admin", GrantOwner, GrantEditor} {
		if !eng.canEditDomain(role) {
			t.Fatalf("canEditDomain(%q) should be true", role)
		}
	}

	// 不可编辑角色
	for _, role := range []string{GrantViewer, "", "guest"} {
		if eng.canEditDomain(role) {
			t.Fatalf("canEditDomain(%q) should be false", role)
		}
	}
}

func TestMaskLabel(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{MaskMask, "掩码"},
		{MaskHash, "哈希"},
		{"", "明文"},
		{"unknown", "明文"},
	}
	for _, tc := range cases {
		if got := maskLabel(tc.input); got != tc.want {
			t.Fatalf("maskLabel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestMapOrKeep(t *testing.T) {
	m := map[string]string{"old_name": "new_name", "foo": "bar"}

	if got := mapOrKeep(m, "old_name"); got != "new_name" {
		t.Fatalf("mapOrKeep(old_name) = %q, want new_name", got)
	}
	if got := mapOrKeep(m, "foo"); got != "bar" {
		t.Fatalf("mapOrKeep(foo) = %q, want bar", got)
	}
	// 不存在的 key 返回 key 本身
	if got := mapOrKeep(m, "missing"); got != "missing" {
		t.Fatalf("mapOrKeep(missing) = %q, want missing", got)
	}
}

func TestDomainPermissionChecks(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(20)

	// 创建域，创建者自动成为 owner
	owner := "alice"
	dom, err := eng.CreateDomain(ctx, tenant, owner, &Domain{Name: "权限测试域", Status: StatusActive})
	require.NoError(t, err)

	// 创建者应该是 owner
	role, err := eng.myDomainRole(ctx, tenant, owner, false, dom.ID)
	require.NoError(t, err)
	require.Equal(t, GrantOwner, role)

	// owner 可以编辑
	require.True(t, eng.canEditDomain(role))

	// 普通 viewer 不能编辑
	viewerRole, err := eng.myDomainRole(ctx, tenant, "bob", false, dom.ID)
	require.NoError(t, err)
	require.Equal(t, "", viewerRole) // 没有授权 → 空角色
	require.False(t, eng.canEditDomain(viewerRole))

	// 授权 viewer
	_, err = eng.CreateGrant(ctx, tenant, owner, &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "bob",
		SubjectName: "Bob", Role: GrantViewer,
	})
	require.NoError(t, err)

	viewerRole2, err := eng.myDomainRole(ctx, tenant, "bob", false, dom.ID)
	require.NoError(t, err)
	require.Equal(t, GrantViewer, viewerRole2)
	require.False(t, eng.canEditDomain(viewerRole2))

	// 升级为 editor
	editorGrant, err := eng.CreateGrant(ctx, tenant, owner, &Grant{
		DomainID: dom.ID, SubjectType: SubjectUser, SubjectID: "bob",
		SubjectName: "Bob", Role: GrantEditor,
	})
	require.NoError(t, err)
	_ = editorGrant

	// admin 总是可以编辑
	require.True(t, eng.canEditDomain("admin"))
}

func TestDomainLifecycleWithAudit(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(30)
	const user = "auditor"

	// 创建域
	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "审计测试域", Status: StatusActive})
	require.NoError(t, err)
	require.NotEmpty(t, dom.ID)
	require.Equal(t, StatusActive, dom.Status)
	require.Equal(t, user, dom.CreatedBy)

	// 验证审计日志
	audits, err := eng.Repo().ListAudits(ctx, tenant, 50)
	require.NoError(t, err)
	foundCreate := false
	for _, a := range audits {
		if a.Action == AuditDomainCreate && a.Target == "domain:"+dom.Name {
			foundCreate = true
			break
		}
	}
	require.True(t, foundCreate, "应存在域创建审计记录")

	// 更新域
	dom.Description = "更新后的描述"
	_, err = eng.UpdateDomain(ctx, tenant, user, dom)
	require.NoError(t, err)

	// 验证变更日志
	changes, err := eng.Repo().ListChanges(ctx, tenant, "", "")
	require.NoError(t, err)
	foundUpdate := false
	for _, c := range changes {
		if c.Section == "域" && c.Op == "编辑" {
			foundUpdate = true
			break
		}
	}
	require.True(t, foundUpdate, "应存在域编辑变更记录")

	// 删除域
	err = eng.DeleteDomain(ctx, tenant, user, dom.ID)
	require.NoError(t, err)

	// 验证删除审计
	audits2, err := eng.Repo().ListAudits(ctx, tenant, 50)
	require.NoError(t, err)
	foundDelete := false
	for _, a := range audits2 {
		if a.Action == AuditDomainDelete && a.Target == "domain:"+dom.Name {
			foundDelete = true
			break
		}
	}
	require.True(t, foundDelete, "应存在域删除审计记录")
}

func TestDuplicateDomain(t *testing.T) {
	ctx := context.Background()
	eng, _ := newTestEngine(t)
	const tenant = uint64(40)
	const user = "duplicator"

	// 创建源域
	dom, err := eng.CreateDomain(ctx, tenant, user, &Domain{Name: "源域", Status: StatusActive})
	require.NoError(t, err)

	// 添加对象
	obj, err := eng.CreateObject(ctx, tenant, user, &Object{DomainID: dom.ID, Name: "源对象"})
	require.NoError(t, err)

	// 添加属性
	_, err = eng.CreateAttribute(ctx, tenant, user, &Attribute{
		ObjectID: obj.ID, Name: "源属性", Type: AttrString,
	})
	require.NoError(t, err)

	// 复制域
	dup, err := eng.DuplicateDomain(ctx, tenant, user, dom.ID)
	require.NoError(t, err)
	require.NotEqual(t, dom.ID, dup.ID)
	require.Equal(t, "源域 副本", dup.Name)

	// 验证复制的对象
	dupObjs, err := eng.Repo().ListObjects(ctx, tenant, dup.ID)
	require.NoError(t, err)
	require.Len(t, dupObjs, 1)
	require.Equal(t, "源对象", dupObjs[0].Name)
	require.Equal(t, dup.ID, dupObjs[0].DomainID)

	// 验证复制的属性
	dupAttrs, err := eng.Repo().ListAttributes(ctx, tenant, dupObjs[0].ID)
	require.NoError(t, err)
	require.Len(t, dupAttrs, 1)
	require.Equal(t, "源属性", dupAttrs[0].Name)
}

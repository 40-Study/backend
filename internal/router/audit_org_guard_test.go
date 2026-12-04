package router

// GD0 B0c: middleware.AuditOrg gắn organization_id lấy từ URL param, nên chỉ an toàn khi param đó ĐÃ được phân quyền. Test
// đọc mã nguồn router: mọi lời gọi AuditOrg phải là đối số trực tiếp của một lời đăng ký route, và đứng SAU
// RequireOrgPermission/RequireOrgAnyPermission trên CÙNG param trong chính lời đăng ký đó.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func calleeName(call *ast.CallExpr) string {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	if id, ok := call.Fun.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func stringArg(call *ast.CallExpr, i int) (string, bool) {
	if i >= len(call.Args) {
		return "", false
	}
	lit, ok := call.Args[i].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}

func TestAuditOrg_LuonSauRequireOrgPermissionCungParam(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Mọi lời gọi AuditOrg phải nằm trong danh sách đối số của một lời gọi khác (đăng ký route).
		direct := map[*ast.CallExpr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			route, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			guarded := map[string]bool{}
			for _, arg := range route.Args {
				call, ok := arg.(*ast.CallExpr)
				if !ok {
					continue
				}
				switch calleeName(call) {
				case "RequireOrgPermission", "RequireOrgAnyPermission":
					if p, ok := stringArg(call, 0); ok {
						guarded[p] = true
					}
				case "AuditOrg":
					direct[call] = true
					found++
					p, ok := stringArg(call, 4)
					if !ok {
						t.Errorf("%s: AuditOrg phải nhận orgParam là chuỗi hằng", fset.Position(call.Pos()))
					} else if !guarded[p] {
						t.Errorf("%s: AuditOrg(orgParam=%q) không đứng sau RequireOrgPermission/RequireOrgAnyPermission(%q) trong cùng route",
							fset.Position(call.Pos()), p, p)
					}
				}
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && calleeName(call) == "AuditOrg" && !direct[call] {
				t.Errorf("%s: AuditOrg phải là đối số trực tiếp của lời đăng ký route (không gán qua biến)", fset.Position(call.Pos()))
			}
			return true
		})
	}
	if found == 0 {
		t.Fatal("không tìm thấy lời gọi AuditOrg nào: test không còn kiểm gì")
	}
}

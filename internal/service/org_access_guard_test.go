package service

// GD0 B0b (CI guard, không cần DB): mọi đường nâng quyền theo tổ chức phải đi qua service/org_access.go (orgAllows,
// orgManagesClass, managedOrgIDsOf) để luật fail-closed (tổ chức còn sống, đúng tổ chức của tài nguyên, không tính system
// role, khoá phí sàn) chỉ có MỘT bản. Gọi thẳng PermissionChecker.HasOrgRolePermission / HasAnyOrgRolePermission ở chỗ khác
// là chép lại luật: test đỏ.
// Ngoại lệ: chính org_access.go và package middleware (nơi định nghĩa). File _test.go không tính (fake authorizer).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestOrgAccessGuard_KhongGoiHasOrgRolePermissionNgoaiOrgAccess(t *testing.T) {
	root, err := filepath.Abs("..") // internal/
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{filepath.Join(root, "service", "org_access.go"): true}
	middlewareDir := filepath.Join(root, "middleware") + string(filepath.Separator)

	var offenders []string
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if allowed[path] || strings.HasPrefix(path, middlewareDir) {
			return nil
		}
		scanned++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "HasOrgRolePermission" || sel.Sel.Name == "HasAnyOrgRolePermission") {
				rel, _ := filepath.Rel(root, path)
				offenders = append(offenders, rel+":"+strconv.Itoa(fset.Position(call.Pos()).Line))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 100 {
		t.Fatalf("chỉ quét được %d file trong %s: đường dẫn gốc sai, guard không còn tác dụng", scanned, root)
	}
	if len(offenders) > 0 {
		t.Fatalf("gọi HasOrgRolePermission / HasAnyOrgRolePermission ngoài service/org_access.go và middleware (dùng orgAllows / orgManagesClass / managedOrgIDsOf): %v", offenders)
	}
}

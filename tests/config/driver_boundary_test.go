package tests

import (
	"bufio"
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	pingwinModulePath     = "github.com/tyemirov/pingwin"
	driverPackageRoot     = "internal/db/driver"
	driverImportPath      = pingwinModulePath + "/" + driverPackageRoot
	testDatabaseImport    = pingwinModulePath + "/internal/db/dbtest"
	gormImportPath        = "gorm.io/gorm"
	gormDriverPrefix      = "gorm.io/driver/"
	engineModulesFileName = "engine_modules.txt"
)

// driverImportDirectories may import the GORM driver package.
var driverImportDirectories = map[string]bool{
	"internal/db":        true,
	"internal/db/dbtest": true,
}

func TestOnlyTheDriverPackageUsesTheDatabaseEngine(t *testing.T) {
	enginePrefixes := readEngineModulePrefixes(t)

	var violations []string
	walkErr := filepath.WalkDir(repoPath("."), func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relativePath := repoRelativePath(t, filePath)
		if entry.IsDir() {
			if relativePath == driverPackageRoot || shouldSkipGORMContractDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(filePath) != ".go" || strings.HasSuffix(filePath, ".pb.go") {
			return nil
		}
		source, readErr := os.ReadFile(filePath)
		if readErr != nil {
			return readErr
		}
		fileViolations, parseErr := inspectDriverBoundary(relativePath, source, enginePrefixes)
		if parseErr != nil {
			return parseErr
		}
		violations = append(violations, fileViolations...)
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk source tree: %v", walkErr)
	}
	if len(violations) > 0 {
		t.Fatalf("database driver boundary violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestEngineModulePrefixesMatchTheDriver(t *testing.T) {
	enginePrefixes := readEngineModulePrefixes(t)
	if len(enginePrefixes) == 0 {
		t.Fatal("the driver package lists no engine module prefixes")
	}

	requiredModules := readRequiredModules(t)
	for _, prefix := range enginePrefixes {
		if !anyHasPrefix(requiredModules, prefix) {
			t.Errorf("engine module prefix %s matches no module in go.mod", prefix)
		}
	}

	walkErr := filepath.WalkDir(repoPath(driverPackageRoot), func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(filePath) != ".go" || strings.HasSuffix(filePath, "_test.go") {
			return err
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), filePath, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		for _, importSpec := range file.Imports {
			importPath, unquoteErr := strconv.Unquote(importSpec.Path.Value)
			if unquoteErr != nil {
				return unquoteErr
			}
			if isThirdPartyImport(importPath) && !isGORMImport(importPath) && !hasAnyPrefix(importPath, enginePrefixes) {
				t.Errorf("driver import %s in %s has no engine module prefix in %s", importPath, repoRelativePath(t, filePath), engineModulesFileName)
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk driver package: %v", walkErr)
	}
}

func TestDriverBoundaryDetectsEngineUse(t *testing.T) {
	enginePrefixes := []string{"example.com/engine/"}
	testCases := []struct {
		name   string
		path   string
		source string
	}{
		{name: "engine driver import", path: "internal/tenant/repository_test.go", source: "package fixture\nimport _ \"example.com/engine/gormdriver\""},
		{name: "engine library import", path: "internal/tenant/repository_test.go", source: "package fixture\nimport _ \"example.com/engine/library\""},
		{name: "other GORM driver import", path: "internal/tenant/repository.go", source: "package fixture\nimport _ \"gorm.io/driver/other\""},
		{name: "gorm open call", path: "internal/tenant/repository.go", source: "package fixture\nimport \"gorm.io/gorm\"\nfunc fixture() { gorm.Open(dialector, &gorm.Config{}) }"},
		{name: "aliased gorm open call", path: "internal/tenant/repository.go", source: "package fixture\nimport orm \"gorm.io/gorm\"\nfunc fixture() { orm.Open(dialector, &orm.Config{}) }"},
		{name: "gorm open value", path: "internal/tenant/repository.go", source: "package fixture\nimport \"gorm.io/gorm\"\nvar open = gorm.Open"},
		{name: "driver package import in a test", path: "internal/tenant/repository_test.go", source: "package fixture\nimport _ \"" + driverImportPath + "\""},
		{name: "test database package in production code", path: "internal/tenant/repository.go", source: "package fixture\nimport _ \"" + testDatabaseImport + "\""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			violations, err := inspectDriverBoundary(testCase.path, []byte(testCase.source), enginePrefixes)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			if len(violations) == 0 {
				t.Fatal("expected a driver boundary violation")
			}
		})
	}

	acceptedCases := []struct {
		name   string
		path   string
		source string
	}{
		{name: "test database package in a test", path: "internal/tenant/repository_test.go", source: "package fixture\nimport _ \"" + testDatabaseImport + "\""},
		{name: "driver package in the database package", path: "internal/db/db.go", source: "package fixture\nimport _ \"" + driverImportPath + "\""},
		{name: "driver package in the test database package", path: "internal/db/dbtest/dbtest.go", source: "package fixture\nimport _ \"" + driverImportPath + "\""},
		{name: "GORM APIs and other open functions", path: "internal/tenant/repository.go", source: "package fixture\nimport (\n\"os\"\n\"gorm.io/gorm\"\n)\nfunc fixture(database *gorm.DB) { os.Open(\"file\"); database.Migrator().HasTable(\"table\") }"},
	}
	for _, acceptedCase := range acceptedCases {
		t.Run(acceptedCase.name, func(t *testing.T) {
			violations, err := inspectDriverBoundary(acceptedCase.path, []byte(acceptedCase.source), enginePrefixes)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			if len(violations) != 0 {
				t.Fatalf("unexpected driver boundary violations: %v", violations)
			}
		})
	}
}

func inspectDriverBoundary(relativePath string, source []byte, enginePrefixes []string) ([]string, error) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, relativePath, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	directory := path.Dir(relativePath)
	isTestFile := strings.HasSuffix(relativePath, "_test.go")

	var violations []string
	report := func(position token.Pos, message string) {
		violations = append(violations, fileSet.Position(position).String()+": "+message)
	}
	gormAliases := make(map[string]bool)
	for _, importSpec := range file.Imports {
		importPath, err := strconv.Unquote(importSpec.Path.Value)
		if err != nil {
			return nil, err
		}
		switch {
		case hasAnyPrefix(importPath, enginePrefixes) || strings.HasPrefix(importPath, gormDriverPrefix):
			report(importSpec.Pos(), "database engine import "+importPath+" outside the GORM driver")
		case importPath == driverImportPath && !driverImportDirectories[directory]:
			report(importSpec.Pos(), "GORM driver package import outside internal/db and internal/db/dbtest")
		case importPath == testDatabaseImport && !isTestFile:
			report(importSpec.Pos(), "test database package import in production code")
		case importPath == gormImportPath:
			alias := "gorm"
			if importSpec.Name != nil {
				alias = importSpec.Name.Name
			}
			gormAliases[alias] = true
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Open" {
			return true
		}
		if packageName, isPackage := selector.X.(*ast.Ident); isPackage && gormAliases[packageName.Name] {
			report(selector.Pos(), "gorm.Open outside the GORM driver")
		}
		return true
	})
	sort.Strings(violations)
	return violations, nil
}

func readEngineModulePrefixes(t *testing.T) []string {
	t.Helper()
	var prefixes []string
	scanner := bufio.NewScanner(bytes.NewReader(readRepoFile(t, driverPackageRoot, engineModulesFileName)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			prefixes = append(prefixes, line)
		}
	}
	return prefixes
}

func readRequiredModules(t *testing.T) []string {
	t.Helper()
	var modules []string
	inRequireBlock := false
	scanner := bufio.NewScanner(bytes.NewReader(readRepoFile(t, "go.mod")))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		switch {
		case len(fields) == 0:
		case fields[0] == "require" && len(fields) > 1 && fields[1] == "(":
			inRequireBlock = true
		case fields[0] == ")":
			inRequireBlock = false
		case fields[0] == "require" && len(fields) > 2:
			modules = append(modules, fields[1])
		case inRequireBlock:
			modules = append(modules, fields[0])
		}
	}
	return modules
}

func repoRelativePath(t *testing.T, filePath string) string {
	t.Helper()
	relativePath, err := filepath.Rel(repoPath("."), filePath)
	if err != nil {
		t.Fatalf("resolve %s: %v", filePath, err)
	}
	return filepath.ToSlash(relativePath)
}

func isThirdPartyImport(importPath string) bool {
	return strings.Contains(strings.Split(importPath, "/")[0], ".") && !strings.HasPrefix(importPath, pingwinModulePath+"/")
}

func isGORMImport(importPath string) bool {
	return importPath == gormImportPath || strings.HasPrefix(importPath, gormImportPath+"/")
}

func hasAnyPrefix(value string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

func anyHasPrefix(values []string, prefix string) bool {
	for _, value := range values {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}

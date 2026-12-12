package studio

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// externalURLPattern 匹配任意 http(s) 外链。Studio 面板必须完全离线可用，
// 内嵌资源（模板 / CSS / JS / SVG）不得引用任何远程资源。
var externalURLPattern = regexp.MustCompile(`(?i)https?://`)

// panelRoutes 原生面板页面路由（与旧 React 路由保持一致）。
var panelRoutes = []string{
	"/",
	"/chaos",
	"/cluster",
	"/learning",
	"/marketplace",
	"/help",
	"/autonomy",
	"/skills",
	"/a2a-interop",
	"/realtime",
}

// staticAssets 面板依赖的静态资源。
var staticAssets = []string{
	"/static/styles.css",
	"/static/app.js",
	"/static/learning.js",
}

// TestPanelPagesServedOffline 校验每个面板路由都由内嵌模板返回 HTML，
// 且页面正文不含任何 http(s) 外链（离线单二进制验收）。
func TestPanelPagesServedOffline(t *testing.T) {
	h := NewStudioHandler()
	for _, path := range append(append([]string{}, panelRoutes...), "/dashboard/learning") {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 状态码 = %d, want 200 (body=%s)", path, rec.Code, rec.Body.String())
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", path, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<!DOCTYPE html>") {
			t.Errorf("GET %s 未返回 HTML 文档", path)
		}
		if m := externalURLPattern.FindString(body); m != "" {
			t.Errorf("GET %s 页面含外链 %q（离线面板禁止远程资源）", path, m)
		}
		if strings.Contains(body, "cdn.jsdelivr.net") {
			t.Errorf("GET %s 仍引用 cdn.jsdelivr.net", path)
		}
	}
}

// TestStaticAssetsServedOffline 校验内嵌静态资源可访问且不含远程引用。
func TestStaticAssetsServedOffline(t *testing.T) {
	h := NewStudioHandler()
	for _, path := range staticAssets {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 状态码 = %d, want 200", path, rec.Code)
			continue
		}
		if body := rec.Body.String(); body == "" {
			t.Errorf("GET %s 返回空内容", path)
		} else if m := externalURLPattern.FindString(body); m != "" {
			t.Errorf("GET %s 含外链 %q", path, m)
		}
	}
}

// TestEmbeddedAssetsOffline 遍历磁盘上的内嵌资源目录，断言没有外链。
// 这是「go:embed 覆盖全部静态文件」的离线侧守卫（覆盖关系另由
// TestEmbedCoversAllAssetFiles 校验）。
func TestEmbeddedAssetsOffline(t *testing.T) {
	found := 0
	err := filepath.WalkDir("assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		found++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if m := externalURLPattern.FindString(string(data)); m != "" {
			t.Errorf("%s 含外链 %q（离线面板禁止远程资源）", path, m)
		}
		if strings.Contains(string(data), "cdn.jsdelivr.net") {
			t.Errorf("%s 仍引用 cdn.jsdelivr.net", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 assets 目录失败（应存在内嵌资源）: %v", err)
	}
	if found == 0 {
		t.Fatal("assets 目录为空，面板资源必须经 go:embed 内嵌")
	}
}

// TestRootPageReferencesEmbeddedAssets 校验根页面只引用本地 /static/ 资源。
func TestRootPageReferencesEmbeddedAssets(t *testing.T) {
	h := NewStudioHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	for _, want := range []string{"/static/styles.css", "/static/app.js"} {
		if !strings.Contains(body, want) {
			t.Errorf("根页面缺少本地资源引用 %s", want)
		}
	}
	if strings.Contains(body, "<script src=\"http") || strings.Contains(body, "<link rel=\"stylesheet\" href=\"http") {
		t.Error("根页面存在远程 script/link 引用")
	}
}

// TestUnknownPathStillNotFound 确认未注册页面路径仍返回 404，
// 避免新增根路由后吞掉未知路径。
func TestUnknownPathStillNotFound(t *testing.T) {
	h := NewStudioHandler()
	for _, path := range []string{"/nope", "/dashboard/unknown", "/api/v1/nope"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 状态码 = %d, want 404", path, rec.Code)
		}
	}
}

// TestEmbedCoversAllAssetFiles 校验 go:embed 覆盖 assets/ 下全部文件：
// 磁盘集合与内嵌 FS 集合必须逐一对应，防止新增静态文件漏嵌后运行时 404。
func TestEmbedCoversAllAssetFiles(t *testing.T) {
	onDisk := map[string]bool{}
	err := filepath.WalkDir("assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel("assets", path)
		if err != nil {
			return err
		}
		onDisk[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatalf("遍历磁盘 assets 失败: %v", err)
	}

	embedded := map[string]bool{}
	err = fs.WalkDir(assetsFS, "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel("assets", filepath.FromSlash(path))
		if err != nil {
			return err
		}
		embedded[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatalf("遍历内嵌 assets 失败: %v", err)
	}

	for name := range onDisk {
		if !embedded[name] {
			t.Errorf("go:embed 遗漏静态文件 %s", name)
		}
	}
	for name := range embedded {
		if !onDisk[name] {
			t.Errorf("内嵌 FS 含磁盘不存在的文件 %s", name)
		}
	}
	if len(onDisk) == 0 {
		t.Fatal("assets 目录为空")
	}
}

// TestStaticFilesMatchEmbed 校验 /static/ 响应体与内嵌文件逐字节一致。
func TestStaticFilesMatchEmbed(t *testing.T) {
	h := NewStudioHandler()
	for _, name := range []string{"styles.css", "app.js", "learning.js"} {
		want, err := fs.ReadFile(assetsFS, "assets/static/"+name)
		if err != nil {
			t.Fatalf("读取内嵌 %s 失败: %v", name, err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/"+name, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /static/%s 状态码 = %d", name, rec.Code)
		}
		if got := rec.Body.String(); got != string(want) {
			t.Errorf("/static/%s 响应体与内嵌文件不一致", name)
		}
	}
}

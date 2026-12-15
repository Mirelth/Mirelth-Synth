// web.go — Studio 原生离线面板（go:embed + html/template + 内联 SVG 图表）
//
// 面板资源全部编译进二进制：模板与静态文件经 go:embed 内嵌，
// 浏览器只访问本地 /static/ 路径，不依赖 Node、npm 或任何远程 CDN。
package studio

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"net/http"
)

//go:embed all:assets
var assetsFS embed.FS

var (
	// studioTemplates 内嵌页面模板（index.html 面板壳 + learning.html 独立学习页）。
	studioTemplates = template.Must(template.ParseFS(assetsFS, "assets/templates/*.html"))
	// staticFiles 内嵌 CSS/JS 资源。
	staticFiles = mustSubFS(assetsFS, "assets/static")
	// staticHandler 仅暴露 /static/ 前缀下的内嵌资源。
	staticHandler = http.StripPrefix("/static/", http.FileServer(http.FS(staticFiles)))
)

// mustSubFS 返回子目录 FS；内嵌目录缺失属于构建期错误，直接 panic。
func mustSubFS(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic("studio: 内嵌资源目录缺失: " + dir + ": " + err.Error())
	}
	return sub
}

// pageData 模板渲染数据。
type pageData struct {
	Title string
}

// panelTitles 面板路由 → 页面标题。
var panelTitles = map[string]string{
	"/playground":    "Playground · Synth Studio",
	"/graph":         "StateGraph & HITL · Synth Studio",
	"/wasm-security": "WASM 安全与签名 · Synth Studio",
	"/eval":          "Eval 回归评测 · Synth Studio",
	"/":              "系统概览 · Synth Studio",
	"/chaos":        "混沌实验 · Synth Studio",
	"/cluster":      "集群 · Synth Studio",
	"/learning":     "学习监控 · Synth Studio",
	"/marketplace":  "Agent 市场 · Synth Studio",
	"/help":         "帮助 · Synth Studio",
	"/autonomy":     "自治目标 · Synth Studio",
	"/skills":       "技能库 · Synth Studio",
	"/a2a-interop":  "A2A 协议互操作 · Synth Studio",
	"/realtime":     "实时控制台 · Synth Studio",
	"/runtime":      "运行时 · Synth Studio",
	"/wasm-signing": "WASM 验签 · Synth Studio",
	"/checkpoints":  "Checkpoint 回放 · Synth Studio",
}

// index 渲染面板壳；前端 Vanilla JS 按路径切换面板内容。
func (h *StudioHandler) index(w http.ResponseWriter, r *http.Request) {
	title, ok := panelTitles[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	renderTemplate(w, "index.html", pageData{Title: title})
}

// learningDashboard 渲染独立学习可视化页（保留原有 /dashboard/learning 路由）。
func (h *StudioHandler) learningDashboard(w http.ResponseWriter, _ *http.Request) {
	renderTemplate(w, "learning.html", pageData{Title: "学习可视化 · Synth Studio"})
}

// renderTemplate 先渲染到缓冲区再写响应，避免模板错误造成半截页面。
func renderTemplate(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := studioTemplates.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "模板渲染失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

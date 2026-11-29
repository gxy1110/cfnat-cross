package publish

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cfnat-cross/internal/model"
)

const defaultSubTemplate = `# cfnat-cross 优选结果
# 更新时间: {{time}}  共 {{count}} 个
{{ips}}
`

func (p *Publisher) subscription(results []model.Result) Report {
	cfg := p.cfg.Publish.Sub
	text, err := p.RenderSubscription(results)
	if err != nil {
		return Report{Target: "sub", Message: err.Error()}
	}
	if strings.TrimSpace(cfg.File) != "" {
		path := cfg.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.dir, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return Report{Target: "sub", Message: err.Error()}
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return Report{Target: "sub", Message: err.Error()}
		}
	}
	return Report{Target: "sub", OK: true, Message: fmt.Sprintf("已生成订阅（%d 字节）", len(text))}
}

// RenderSubscription 按模板渲染订阅内容。
func (p *Publisher) RenderSubscription(results []model.Result) (string, error) {
	tpl := defaultSubTemplate
	if path := strings.TrimSpace(p.cfg.Publish.Sub.Template); path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.dir, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("读取订阅模板失败: %w", err)
		}
		tpl = string(data)
	}
	first := model.Result{Port: 443}
	if len(results) > 0 {
		first = results[0]
	}
	out := tpl
	out = strings.ReplaceAll(out, "{{ips}}", strings.TrimRight(RenderText(results), "\n"))
	out = strings.ReplaceAll(out, "{{text}}", strings.TrimRight(RenderText(results), "\n"))
	out = strings.ReplaceAll(out, "{{ip}}", first.IP)
	out = strings.ReplaceAll(out, "{{port}}", fmt.Sprint(first.Port))
	out = strings.ReplaceAll(out, "{{addr}}", fmt.Sprintf("%s:%d", first.IP, first.Port))
	out = strings.ReplaceAll(out, "{{colo}}", first.Colo)
	out = strings.ReplaceAll(out, "{{delay}}", fmt.Sprint(first.DelayMs))
	out = strings.ReplaceAll(out, "{{name}}", fmt.Sprintf("%s-%dms", coloName(first.Colo), first.DelayMs))
	out = strings.ReplaceAll(out, "{{count}}", fmt.Sprint(len(results)))
	out = strings.ReplaceAll(out, "{{time}}", time.Now().Format("2006-01-02 15:04:05"))
	return out, nil
}

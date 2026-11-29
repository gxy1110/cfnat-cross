// Package webui 内嵌管理界面静态资源。
package webui

import "embed"

//go:embed assets
var FS embed.FS

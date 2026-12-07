package pagetree

import "embed"

//go:embed assets/admin.html assets/keys.html assets/theme.html assets/contentadmin.js assets/keys.js assets/theme.js assets/theme-switch.js assets/role-gate.js assets/vditor
var assetsFS embed.FS

//go:embed theme-default
var themeDefaultFS embed.FS

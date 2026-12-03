package skills

import "embed"

// FS bundles the canonical dxh agent skill (dxh/SKILL.md and dxh/references/guide.md)
// directly inside the dxh binary so `dxh skill install` works from anywhere.
//
//go:embed dxh/SKILL.md dxh/references/guide.md
var FS embed.FS

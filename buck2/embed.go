// Package buck2 supplies the workspace files embedded in cmk.
package buck2

import "embed"

// Files contains the shared workspace and both compiler presets. List hidden configuration
// files explicitly so local overrides and build state stay out of new projects.
//
//go:embed template/.buckconfig template/.gitignore template/.clang-format template/.clang-tidy
//go:embed template/remote
//go:embed template/buck2 template/PACKAGE template/app template/math template/buck clang/buck gcc/buck
var Files embed.FS

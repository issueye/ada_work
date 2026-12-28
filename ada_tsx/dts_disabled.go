//go:build mygo_noinspector

package tsx

// bound writes declarations only in development builds.
func (a *App) bound() {}

func (a *App) devTypes() {}

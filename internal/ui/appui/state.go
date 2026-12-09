package appui

// State is the gob-encodable UI state carried across tan dev hot reloads.
type State struct {
	Form Form
}

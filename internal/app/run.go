package app

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Version is the application version, set by Run from the value main was
// built with (version.go at the repository root).
var Version = "dev"

// Run builds the menu and runs the application window until it is closed.
// assets is the built frontend (frontend/dist), which only package main can
// embed, since go:embed cannot reach above its own directory.
func Run(assets embed.FS, version string) error {
	Version = version
	app := NewApp()

	appMenu := menu.NewMenu()

	fileMenu := appMenu.AddSubmenu("File")
	fileMenu.AddText("Open Database", keys.CmdOrCtrl("o"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:open-database")
	})
	fileMenu.AddText("Import Timeline...", keys.CmdOrCtrl("i"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:import-csv")
	})
	fileMenu.AddText("Import Folder (Recursive)...", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:import-folder-recursive")
	})
	fileMenu.AddText("Imports...", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:imports")
	})
	fileMenu.AddSeparator()
	fileMenu.AddText("Close Database", keys.CmdOrCtrl("w"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:close-database")
	})
	fileMenu.AddSeparator()
	fileMenu.AddText("Export CSV", keys.CmdOrCtrl("e"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:export-csv")
	})
	fileMenu.AddSeparator()
	fileMenu.AddText("Quit", keys.CmdOrCtrl("q"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:quit")
	})

	editMenu := appMenu.AddSubmenu("Edit")
	editMenu.AddText("Cut", keys.CmdOrCtrl("x"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:cut")
	})
	editMenu.AddText("Copy", keys.CmdOrCtrl("c"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:copy")
	})
	editMenu.AddText("Paste", keys.CmdOrCtrl("v"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:paste")
	})
	editMenu.AddText("Select All", keys.CmdOrCtrl("a"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:select-all")
	})

	viewMenu := appMenu.AddSubmenu("View")
	viewMenu.AddText("Theme...", keys.CmdOrCtrl("t"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:theme")
	})

	toolsMenu := appMenu.AddSubmenu("Tools")
	toolsMenu.AddText("Recount Events", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:recount-events")
	})
	toolsMenu.AddText("Settings...", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:settings")
	})

	helpMenu := appMenu.AddSubmenu("Help")
	helpMenu.AddText("User Guide", keys.Key("F1"), func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:help")
	})
	helpMenu.AddSeparator()
	helpMenu.AddText("Logging...", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:logging")
	})
	helpMenu.AddSeparator()
	helpMenu.AddText("About 4n6time", nil, func(cd *menu.CallbackData) {
		runtime.EventsEmit(app.ctx, "menu:about")
	})

	return wails.Run(&options.App{
		Title:  "4n6time v" + Version + " - Forensic Timeline Viewer",
		Width:  1400,
		Height: 900,
		Menu:   appMenu,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:     app.startup,
		OnShutdown:    app.shutdown,
		OnBeforeClose: app.OnBeforeClose,
		Bind: []interface{}{
			app,
		},
	})
}

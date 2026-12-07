// 檔案用途：TubeRelay｜影流轉 應用程式主進入點（Entry Point）。
// 運作方式：使用 Wails v2 將前端靜態資源（frontend/）與應用程式圖示（build/appicon.png）
//          透過 Go embed 直接編譯進單一執行檔，啟動各作業系統原生的 WebView 視窗
//          （Linux WebKit2GTK / macOS WebKit / Windows 11 WebView2），並綁定 Go 後端
//          App 結構體提供原生 IPC 呼叫，完全不需架設本機 HTTP 伺服器。
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/sys9712/TubeRelay/internal/models"
)

// assets 嵌入整個 frontend/ 目錄（HTML/CSS/JS），供 Wails AssetServer 直接從記憶體提供畫面。
//
//go:embed all:frontend
var assets embed.FS

// appIcon 嵌入 1024x1024 透明圓角應用程式圖示，供 Linux 視窗圖示與 macOS About 對話框使用。
//
//go:embed build/appicon.png
var appIcon []byte

// main 初始化後端核心服務（設定、帳號、任務佇列）並啟動 Wails 桌面視窗事件迴圈。
func main() {
	app, err := NewApp()
	if err != nil {
		log.Fatal(err)
	}

	err = wails.Run(&options.App{
		Title:     models.AppDisplayName + " v" + models.AppVersion,
		Width:     1140,
		Height:    820,
		MinWidth:  920,
		MinHeight: 650,
		BackgroundColour: &options.RGBA{
			R: 15, G: 23, B: 42, A: 255, // 與前端深海藍主題一致，避免啟動瞬間白屏閃爍
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.startup,  // 視窗啟動時注入 Wails runtime context
		OnShutdown: app.shutdown, // 視窗關閉時取消所有背景任務並釋放資源
		Bind: []interface{}{
			app, // 將 App 的所有公開方法暴露給前端 window.go.main.App 呼叫
		},
		Linux: &linux.Options{
			Icon:             appIcon,
			WebviewGpuPolicy: linux.WebviewGpuPolicyOnDemand,
		},
		Mac: &mac.Options{
			About: &mac.AboutInfo{
				Title:   models.AppDisplayName,
				Message: "跨平台單機版影音下載、轉檔與 YouTube 指定帳號上傳工具",
				Icon:    appIcon,
			},
		},
		Windows: &windows.Options{
			Theme: windows.Dark, // Windows 11 原生深色標題列
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}

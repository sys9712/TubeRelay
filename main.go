// 檔案用途：行雲流影 應用程式主進入點（Entry Point）。
// 運作方式：使用 Wails v3.2.0 將前端靜態資源（frontend/）與應用程式圖示（build/appicon.png）
//          透過 Go embed 直接編譯進單一執行檔，啟動各作業系統原生的 WebView 視窗
//          （Linux GTK4 + WebKitGTK 6.0 / macOS WebKit / Windows 11 WebView2），
//          並將 App 註冊為 Wails v3 Service 提供原生 IPC 呼叫，完全不需架設本機 HTTP 伺服器。
package main

import (
	"embed"
	"io/fs"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/sys9712/TubeRelay/internal/models"
)

// assets 嵌入整個 frontend/ 目錄（HTML/CSS/JS/bindings），供 Wails v3 AssetServer 直接從記憶體提供畫面。
//
//go:embed all:frontend
var assets embed.FS

// appIcon 嵌入 1024x1024 透明圓角應用程式圖示，供視窗圖示與 macOS About 對話框使用。
//
//go:embed build/appicon.png
var appIcon []byte

func init() {
	// 註冊自訂事件型別，供 Wails v3 事件匯流排與 bindings 產生器建立強型別契約。
	application.RegisterEvent[models.MediaTask]("task:updated")
	application.RegisterEvent[string]("log:line")
	application.RegisterEvent[[]models.YouTubeAccount]("accounts:updated")
	application.RegisterEvent[models.BinaryStatus]("binaries:updated")
}

// main 初始化後端核心服務（設定、帳號、任務佇列）並啟動 Wails v3 桌面視窗事件迴圈。
func main() {
	service, err := NewApp()
	if err != nil {
		log.Fatal(err)
	}

	frontendFS, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}

	wailsApp := application.New(application.Options{
		Name:        models.AppDisplayName,
		Description: "跨平台單機版影音下載、轉檔與 YouTube 指定帳號上傳工具",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(frontendFS),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		Linux: application.LinuxOptions{
			ProgramName: models.AppName,
		},
	})

	win := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            models.AppDisplayName + " v" + models.AppVersion,
		Width:            1140,
		Height:           820,
		MinWidth:         920,
		MinHeight:        650,
		BackgroundColour: application.NewRGB(15, 23, 42), // 與前端深海藍主題一致，避免啟動瞬間白屏閃爍
		URL:              "/",
		Linux: application.LinuxWindow{
			Icon:             appIcon,
			WebviewGpuPolicy: application.WebviewGpuPolicyOnDemand,
		},
		Windows: application.WindowsWindow{
			Theme: application.Dark, // Windows 11 原生深色標題列
		},
	})

	service.attach(wailsApp, win)

	if err := wailsApp.Run(); err != nil {
		log.Fatal(err)
	}
}

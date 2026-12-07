// 檔案用途：YouTube 上傳統一分派層（Facade）。
// 運作方式：依據目標帳號的 `AuthMode` 自動分派至對應的上傳引擎：
//   - `"api"` → 呼叫 `uploadViaOfficialAPI`（官方 YouTube Data API v3，最穩定且支援純背景上傳）
//   - `"browser"` → 呼叫 `uploadViaBrowserCDP`（本機 Chromium CDP 自動操作 YouTube Studio）
package youtube

import (
	"context"
	"fmt"

	"github.com/sys9712/TubeRelay/internal/models"
)

// UploadResult 封裝影片上傳成功後的 YouTube 影片資訊。
type UploadResult struct {
	VideoID string // 11 碼 YouTube 影片 ID
	URL     string // 完整觀看網址（https://www.youtube.com/watch?v=...）
	Title   string // 最終套用的影片標題
}

// UploadVideo 查找目標帳號（若未指定則取預設帳號），並依其認證模式執行官方 API 或瀏覽器 CDP 上傳。
func UploadVideo(
	ctx context.Context,
	mgr *AccountManager,
	settings models.AppSettings,
	videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc string,
	fallbackTags []string,
	onProgress func(float64, string),
	onLog func(string),
) (*UploadResult, error) {
	var (
		acc *models.YouTubeAccount
		ok  bool
	)
	if opts.AccountID != "" {
		acc, ok = mgr.GetAccount(opts.AccountID)
	} else {
		acc, ok = mgr.GetDefaultAccount()
	}
	if !ok || acc == nil {
		return nil, fmt.Errorf("尚未設定任何 YouTube 帳號，請先至「YouTube 帳號管理」登入")
	}

	var (
		vid, url, title string
		err             error
	)
	if acc.AuthMode == "browser" {
		vid, url, title, err = uploadViaBrowserCDP(
			ctx,
			mgr.ProfilePath(*acc),
			acc.ChannelID,
			videoPath,
			opts,
			fallbackTitle,
			fallbackDesc,
			fallbackTags,
			settings.BrowserExecutablePath,
			settings.BrowserHeadless,
			onProgress,
			onLog,
		)
	} else {
		vid, url, title, err = uploadViaOfficialAPI(
			ctx,
			mgr,
			*acc,
			settings.ClientSecretsPath,
			videoPath,
			opts,
			fallbackTitle,
			fallbackDesc,
			fallbackTags,
			onProgress,
			onLog,
		)
	}
	if err != nil {
		return nil, err
	}
	return &UploadResult{VideoID: vid, URL: url, Title: title}, nil
}

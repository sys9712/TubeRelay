package youtube

import (
	"context"
	"fmt"

	"github.com/sys9712/TubeRelay/internal/models"
)

type UploadResult struct {
	VideoID string
	URL     string
	Title   string
}

// UploadVideo dispatches to either Official YouTube Data API v3 or Browser Studio CDP uploader.
func UploadVideo(
	ctx context.Context,
	mgr *AccountManager,
	settings models.AppSettings,
	videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc string,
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
			onProgress,
			onLog,
		)
	}
	if err != nil {
		return nil, err
	}
	return &UploadResult{VideoID: vid, URL: url, Title: title}, nil
}

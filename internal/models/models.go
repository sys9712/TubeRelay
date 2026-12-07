package models

import "strings"

const (
	AppName        = "TubeRelay"
	AppDisplayName = "TubeRelay｜影流轉"
	AppVersion     = "2.0.0"
)

type OutputFormat string

const (
	FormatMP4Best  OutputFormat = "mp4_best"
	FormatMP41080p OutputFormat = "mp4_1080p"
	FormatMP4720p  OutputFormat = "mp4_720p"
	FormatMKVBest  OutputFormat = "mkv_best"
	FormatMP3320   OutputFormat = "mp3_320"
	FormatM4A256   OutputFormat = "m4a_256"
)

func (f OutputFormat) Extension() string {
	switch f {
	case FormatMKVBest:
		return "mkv"
	case FormatMP3320:
		return "mp3"
	case FormatM4A256:
		return "m4a"
	default:
		return "mp4"
	}
}

func (f OutputFormat) IsAudioOnly() bool {
	return f == FormatMP3320 || f == FormatM4A256
}

type TaskStatus string

const (
	StatusQueued      TaskStatus = "queued"
	StatusDownloading TaskStatus = "downloading"
	StatusConverting  TaskStatus = "converting"
	StatusUploading   TaskStatus = "uploading"
	StatusCompleted   TaskStatus = "completed"
	StatusFailed      TaskStatus = "failed"
	StatusCancelled   TaskStatus = "cancelled"
)

type YouTubeAccount struct {
	AccountID     string `json:"account_id"`
	ChannelID     string `json:"channel_id"`
	ChannelTitle  string `json:"channel_title"`
	CustomLabel   string `json:"custom_label"`
	TokenFilename string `json:"token_filename"`
	IsDefault     bool   `json:"is_default"`
	AuthMode      string `json:"auth_mode"` // "api" | "browser"
	ProfileDir    string `json:"profile_dir"`
	Ready         bool   `json:"ready"`
}

func (a YouTubeAccount) DisplayName() string {
	tag := "[API]"
	if a.AuthMode == "browser" {
		tag = "[瀏覽器]"
	}
	base := a.ChannelTitle
	if a.CustomLabel != "" && a.CustomLabel != a.ChannelTitle {
		base = a.CustomLabel + " (" + a.ChannelTitle + ")"
	}
	if strings.TrimSpace(base) == "" {
		base = a.AccountID
	}
	return tag + " " + base
}

type UploadOptions struct {
	Enabled       bool     `json:"enabled"`
	AccountID     string   `json:"account_id"`
	TitleOverride string   `json:"title_override"`
	Description   string   `json:"description"`
	Tags          []string `json:"tags"`
	PrivacyStatus string   `json:"privacy_status"` // "private" | "unlisted" | "public"
	CategoryID    string   `json:"category_id"`
	MadeForKids   bool     `json:"made_for_kids"`
}

type MediaTask struct {
	TaskID          string        `json:"task_id"`
	URL             string        `json:"url"`
	Title           string        `json:"title"`
	OutputDir       string        `json:"output_dir"`
	OutputFormat    OutputFormat  `json:"output_format"`
	UploadOptions   UploadOptions `json:"upload_options"`
	Status          TaskStatus    `json:"status"`
	Progress        float64       `json:"progress"`
	SpeedText       string        `json:"speed_text"`
	ETAText         string        `json:"eta_text"`
	OutputPath      string        `json:"output_path"`
	ThumbnailPath   string        `json:"thumbnail_path"`
	YouTubeVideoID  string        `json:"youtube_video_id"`
	YouTubeURL      string        `json:"youtube_url"`
	ErrorMessage    string        `json:"error_message"`
	SourceLocalFile string        `json:"source_local_file"`
}

type AppSettings struct {
	OutputDir             string `json:"output_dir"`
	MaxConcurrentTasks    int    `json:"max_concurrent_tasks"`
	FFmpegPath            string `json:"ffmpeg_path"`
	YtDlpPath             string `json:"yt_dlp_path"`
	CookiesBrowser        string `json:"cookies_browser"`
	CookiesFile           string `json:"cookies_file"`
	ClientSecretsPath     string `json:"client_secrets_path"`
	DefaultPrivacy        string `json:"default_privacy"`
	DefaultCategoryID     string `json:"default_category_id"`
	DefaultTags           string `json:"default_tags"`
	DefaultDescription    string `json:"default_description"`
	DefaultMadeForKids    bool   `json:"default_made_for_kids"`
	KeepLocalAfterUpload  bool   `json:"keep_local_after_upload"`
	AutoUploadDefault     bool   `json:"auto_upload_default"`
	BrowserExecutablePath string `json:"browser_executable_path"`
	BrowserHeadless       bool   `json:"browser_headless"`
}

type BinaryStatus struct {
	FFmpegPath   string `json:"ffmpeg_path"`
	FFmpegFound  bool   `json:"ffmpeg_found"`
	YtDlpPath    string `json:"yt_dlp_path"`
	YtDlpFound   bool   `json:"yt_dlp_found"`
	YtDlpVersion string `json:"yt_dlp_version"`
	BrowserPath  string `json:"browser_path"`
	BrowserFound bool   `json:"browser_found"`
}

type YtDlpVersionInfo struct {
	InstalledPath  string `json:"installed_path"`
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	StatusText     string `json:"status_text"`
}

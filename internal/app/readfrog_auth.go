package app

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/netproxy"
	"douyin/internal/readfrog"
)

type readFrogState struct {
	session readfrog.SessionData
	account *readfrog.AccountInfo
	hosted  *readfrog.HostedStatus
	usage   *readfrog.TranscriptUsage

	cfg           readfrog.SubtitleConfig
	cfgReady      bool
	cfgCustomized bool

	checking  bool
	checkGen  int
	statusMsg string

	loginOpen  bool
	pasteOpen  bool
	loginErr   string
	tokenDraft string
	tokenBox   ui.Handle
	fontCustom bool
	fontDraft  string
	fontBox    ui.Handle
	wv         *mygo.WebView
	pollGen    int

	ytCache   map[string][]rfYTSubtitleCache
	biliCache map[string][]rfBiliSubtitleCache
}

func (a *app) rfProfileDir() string {
	if a == nil || strings.TrimSpace(a.settingsFile) == "" {
		return ""
	}
	return filepath.Dir(a.settingsFile)
}

func (a *app) rfHTTPClient() *http.Client {
	proxyStr := strings.TrimSpace(a.proxyURL)
	var resolver netproxy.Resolver
	if proxyStr != "" {
		_ = resolver.Set(proxyStr)
	}
	return &http.Client{
		Transport: netproxy.NewTransport(func(req *http.Request) (*url.URL, error) {
			if proxyStr != "" {
				if u, err := resolver.Proxy(req); err == nil && u != nil {
					return u, nil
				}
			}
			return (*netproxy.Resolver)(nil).Proxy(req)
		}),
		Timeout: 90 * time.Second,
	}
}

func (a *app) rfClient() *readfrog.Client {
	return readfrog.NewClient("", a.rf.session.SessionToken, a.rfHTTPClient())
}

func (a *app) rfEnsureConfig() {
	if a.rf.cfgReady {
		return
	}
	if a.rf.cfg == (readfrog.SubtitleConfig{}) {
		a.rf.cfg = readfrog.DefaultSubtitleConfig()
	} else {
		a.rf.cfg = a.rf.cfg.Normalized()
	}
	a.rf.cfgReady = true
}

func (a *app) rfConfig() readfrog.SubtitleConfig {
	a.rfEnsureConfig()
	return a.rf.cfg.Normalized()
}

func (a *app) rfTouchConfig() {
	a.rfEnsureConfig()
	a.rf.cfg = a.rf.cfg.Normalized()
	a.rf.cfgCustomized = true
}

func (a *app) rfEnableDefaultsOnLogin() {
	a.rfEnsureConfig()
	if a.rf.cfgCustomized {
		return
	}
	a.rf.cfg.AutoTranslate = true
	a.rf.cfg.AISegmentation = true
	a.rf.cfg.ContextAware = true
	a.rf.cfgCustomized = true
}

func (a *app) rfLoggedIn() bool {
	return strings.TrimSpace(a.rf.session.SessionToken) != ""
}

func (a *app) rfAutoTranslateEnabled() bool {
	return a.rfLoggedIn() && a.rfConfig().AutoTranslate
}

func (a *app) rfCanUseHostedTranslate() bool {
	return a.rfAutoTranslateEnabled()
}

func (a *app) rfCanUseCloudTranscribe() bool {
	return a.rfLoggedIn() && a.rfConfig().CloudTranscribe
}

func (a *app) rfTargetLang() string {
	return a.rfConfig().TargetLang
}

func (a *app) rfSelectedModel() (*readfrog.HostedModel, string) {
	modelID := strings.TrimSpace(a.rf.session.SelectedModel)
	if modelID != "" && a.rf.hosted != nil {
		for i := range a.rf.hosted.Models {
			if a.rf.hosted.Models[i].ID == modelID {
				return &a.rf.hosted.Models[i], modelID
			}
		}
	}
	return nil, modelID
}

func (a *app) rfSelectedReasoning(modelID string) string {
	if a.rf.session.ModelReasoning == nil {
		return ""
	}
	r := strings.TrimSpace(a.rf.session.ModelReasoning[modelID])
	if r == "" || r == "default" {
		return ""
	}
	return r
}

func (a *app) rfSetModelReasoning(modelID, effort string) {
	effort = strings.TrimSpace(effort)
	if effort == "default" {
		effort = ""
	}
	if a.rf.session.ModelReasoning == nil {
		if effort == "" {
			return
		}
		a.rf.session.ModelReasoning = map[string]string{}
	}
	if effort == "" {
		delete(a.rf.session.ModelReasoning, modelID)
	} else {
		a.rf.session.ModelReasoning[modelID] = effort
	}
	_ = readfrog.SaveSession(a.rfProfileDir(), a.rf.session)
	a.rfSyncAISubFields()
}

func (a *app) rfStreamOptions() readfrog.StreamOptions {
	m, modelID := a.rfSelectedModel()
	tier := strings.TrimSpace(a.rf.session.ModelTier)
	if m != nil && strings.TrimSpace(m.Tier) != "" {
		tier = strings.TrimSpace(m.Tier)
	}
	return readfrog.StreamOptions{
		Model:     modelID,
		ModelTier: tier,
		Reasoning: a.rfSelectedReasoning(modelID),
	}
}

func (a *app) rfSyncAISubFields() {
	modelID := strings.TrimSpace(a.rf.session.SelectedModel)
	a.aiSub.cfg.ReadFrogToken = strings.TrimSpace(a.rf.session.SessionToken)
	a.aiSub.cfg.ReadFrogModel = modelID
	a.aiSub.cfg.ReadFrogReasoning = a.rfSelectedReasoning(modelID)
}

func (a *app) initReadFrog() {
	if a == nil {
		return
	}
	a.rfEnsureConfig()
	data, err := readfrog.LoadSession(a.rfProfileDir())
	if err == nil {
		a.rf.session = data
		if data.Email != "" || data.Name != "" || data.UserID != "" {
			a.rf.account = &readfrog.AccountInfo{
				UserID: data.UserID,
				Name:   data.Name,
				Email:  data.Email,
			}
		}
	}
	if a.rfLoggedIn() {
		a.rfEnableDefaultsOnLogin()
	}
	a.rfSyncAISubFields()
	if a.rfLoggedIn() {
		a.refreshReadFrogStatus(false)
	}
}

func (a *app) closeReadFrog() {
	if a == nil {
		return
	}
	a.rfDestroyLoginWebView()
	a.rf.loginOpen = false
}

func (a *app) rfDestroyLoginWebView() {
	a.rf.pollGen++
	if a.rf.wv != nil {
		a.rf.wv.Destroy()
		a.rf.wv = nil
	}
}

func (a *app) rfCloseLoginDialog() {
	a.rfDestroyLoginWebView()
	a.rf.loginOpen = false
	a.rf.pasteOpen = false
	a.rf.loginErr = ""
}

func (a *app) rfOpenLoginDialog() {
	a.rf.loginOpen = true
	a.rf.loginErr = ""
	a.rf.tokenDraft = ""
	if a.win == nil {
		a.rf.pasteOpen = true
		a.rf.loginErr = "当前无窗口环境，请粘贴 Read Frog 会话 Token 或 Cookie"
		return
	}
	a.rf.pasteOpen = false
	a.rfStartWebLogin()
}

func (a *app) rfStartWebLogin() {
	a.rfDestroyLoginWebView()
	if a.win == nil {
		a.rf.pasteOpen = true
		return
	}
	wv, err := a.win.NewWebView(mygo.WebViewOptions{
		URL: readfrog.DefaultLoginURL,
	})
	if err != nil {
		a.rf.loginErr = "打开 Read Frog 登录页失败：" + err.Error()
		a.rf.pasteOpen = true
		return
	}
	a.rf.wv = wv
	a.rf.pollGen++
	gen := a.rf.pollGen

	go func() {
		ticker := time.NewTicker(800 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			stop := false
			var foundToken string
			a.call(func() {
				if !a.rf.loginOpen || a.rf.pollGen != gen || a.rf.wv == nil {
					stop = true
					return
				}
				foundToken = findReadFrogSessionCookie()
			})
			if stop {
				return
			}
			if foundToken == "" {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			cl := readfrog.NewClient("", foundToken, a.rfHTTPClient())
			acc, err := cl.GetSession(ctx)
			cancel()
			if err != nil || acc == nil {
				continue
			}
			a.post(func() {
				if !a.rf.loginOpen || a.rf.pollGen != gen {
					return
				}
				a.rfApplyAuthenticatedSession(foundToken, acc)
				a.rfCloseLoginDialog()
				a.toast = "Read Frog 登录成功：" + acc.DisplayName()
			})
			return
		}
	}()
}

func findReadFrogSessionCookie() string {
	for _, domain := range []string{"readfrog.app", "api.readfrog.app"} {
		cs, err := sessionCookies(mygo.DefaultSession(), domain)
		if err != nil {
			continue
		}
		for _, ck := range cs {
			name := strings.ToLower(strings.TrimSpace(ck.Name))
			val := strings.TrimSpace(ck.Value)
			if val != "" && (strings.HasSuffix(name, ".session_token") || name == "session_token") {
				return readfrog.ExtractSessionToken(val)
			}
		}
	}
	return ""
}

func (a *app) rfApplyAuthenticatedSession(token string, acc *readfrog.AccountInfo) {
	a.rf.session.SessionToken = readfrog.ExtractSessionToken(token)
	if acc != nil {
		a.rf.account = acc
		a.rf.session.UserID = acc.UserID
		a.rf.session.Name = acc.Name
		a.rf.session.Email = acc.Email
	}
	_ = readfrog.SaveSession(a.rfProfileDir(), a.rf.session)
	a.rfEnableDefaultsOnLogin()
	a.rfSyncAISubFields()
	a.refreshReadFrogStatus(false)
}

func (a *app) rfImportToken(raw string) {
	tok := readfrog.ExtractSessionToken(raw)
	if tok == "" {
		a.rf.loginErr = "请粘贴有效的 Read Frog 会话 Token 或 Cookie"
		return
	}
	if a.rf.checking {
		return
	}
	a.rf.checking = true
	a.rf.checkGen++
	gen := a.rf.checkGen
	a.rf.loginErr = "正在验证 Read Frog 会话…"
	hc := a.rfHTTPClient()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cl := readfrog.NewClient("", tok, hc)
		acc, err := cl.GetSession(ctx)
		a.post(func() {
			if a.rf.checkGen != gen {
				return
			}
			a.rf.checking = false
			if err != nil || acc == nil {
				if err != nil {
					a.rf.loginErr = err.Error()
				} else {
					a.rf.loginErr = "未检测到有效会话"
				}
				return
			}
			a.rfApplyAuthenticatedSession(tok, acc)
			a.rfCloseLoginDialog()
			a.toast = "Read Frog 登录成功：" + acc.DisplayName()
		})
	}()
}

func (a *app) refreshReadFrogStatus(showToast bool) {
	if !a.rfLoggedIn() {
		a.rf.statusMsg = "未登录 Read Frog 账号"
		if showToast {
			a.toast = a.rf.statusMsg
		}
		return
	}
	if a.rf.checking {
		return
	}
	a.rf.checking = true
	a.rf.checkGen++
	gen := a.rf.checkGen
	cl := a.rfClient()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		defer cancel()
		acc, accErr := cl.GetSession(ctx)
		if accErr != nil {
			a.post(func() {
				if a.rf.checkGen != gen {
					return
				}
				a.rf.checking = false
				a.rf.statusMsg = accErr.Error()
				if showToast {
					a.toast = a.rf.statusMsg
				}
			})
			return
		}
		hosted, hostedErr := cl.HostedStatus(ctx)
		usage, _ := cl.VideoTranscriptUsage(ctx)
		a.post(func() {
			if a.rf.checkGen != gen {
				return
			}
			a.rf.checking = false
			a.rf.account = acc
			a.rf.session.UserID = acc.UserID
			a.rf.session.Name = acc.Name
			a.rf.session.Email = acc.Email
			_ = readfrog.SaveSession(a.rfProfileDir(), a.rf.session)
			if hostedErr == nil {
				a.rf.hosted = hosted
			}
			if usage != nil {
				a.rf.usage = usage
			}
			a.rf.statusMsg = a.rfStatusSummary()
			if showToast {
				a.toast = a.rf.statusMsg
			}
		})
	}()
}

func (a *app) rfLogout() {
	cl := a.rfClient()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = cl.SignOut(ctx)
	}()
	a.rf.session = readfrog.SessionData{}
	a.rf.account = nil
	a.rf.hosted = nil
	a.rf.usage = nil
	a.rf.statusMsg = ""
	_ = readfrog.ClearSession(a.rfProfileDir())
	a.rfSyncAISubFields()
	if a.aiSub.cfg.TranslateMode == aisub.TranslateReadFrog {
		a.aiSub.cfg.TranslateMode = aisub.TranslateFree
	}
	a.toast = "已退出 Read Frog 账号"
}

func (a *app) rfStatusSummary() string {
	if !a.rfLoggedIn() {
		return tl("未登录，登录后可使用 Read Frog 账号额度翻译字幕及云端音频转录")
	}
	name := tl("Read Frog 用户")
	if a.rf.account != nil && a.rf.account.DisplayName() != "" {
		name = a.rf.account.DisplayName()
	}
	parts := []string{tl(fmt.Sprintf("已登录：%s", name))}
	if a.rf.hosted != nil {
		if pct, ok := a.rfRecurringRemainingPct(); ok {
			parts = append(parts, tl(fmt.Sprintf("每周额度剩余 %d%%", pct)))
		} else {
			vs := a.rf.hosted.VideoSubtitles
			if vs.Normal.Available || vs.Advance.Available {
				parts = append(parts, tl("视频翻译额度可用"))
			} else if vs.Normal.UnavailableReason != "" {
				parts = append(parts, tl(fmt.Sprintf("翻译状态：%s", vs.Normal.UnavailableReason)))
			}
		}
	}
	if a.rf.usage != nil && a.rf.usage.LimitMinutes > 0 {
		parts = append(parts, tl(fmt.Sprintf("云端转录剩余 %d/%d 分钟", a.rf.usage.RemainingMinutes, a.rf.usage.LimitMinutes)))
	}
	return strings.Join(parts, " · ")
}

func (a *app) rfRecurringRemainingPct() (int, bool) {
	if a.rf.hosted == nil {
		return 0, false
	}
	for _, p := range a.rf.hosted.Pools {
		if p.PeriodKind == "weekly" || p.PeriodKind == "daily" {
			return rfRemainingPercent(p.UsedPercent), true
		}
	}
	if len(a.rf.hosted.Pools) > 0 {
		return rfRemainingPercent(a.rf.hosted.Pools[0].UsedPercent), true
	}
	return 0, false
}

func (a *app) readFrogLoginDialog(c *ui.Context) {
	if !a.rf.loginOpen {
		return
	}
	open := a.rf.loginOpen
	panelW, panelH, _ := dialogSafeSize(c, 560, 560, 32, 48)
	ui.DialogBase(c.Key("rf-login-dialog"), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.52))
		panel.Width(panelW).Height(panelH).Radius(14).Clip().Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 20, 52, -10, pal.cardShadow).Label(tl("登录 Read Frog 账号"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).Fill().Background(ui.Transparent).Children(func() {
			ui.Column(c).Fill().Children(func() {
				ui.Row(c.Key("rf-dlg-head")).Height(46).PaddingX(16).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl("登录 Read Frog 账号")).FontSize(14.5).FontWeight(600).TextColor(pal.strong)
					ui.Text(c, tl("使用 Read Frog 账号额度翻译视频字幕")).FontSize(12).TextColor(pal.muted).Grow(1).SingleLine()
					toggleTxt := onOff(a.rf.pasteOpen, "网页登录", "粘贴 Token 登录")
					if a.win != nil {
						if ui.Button(c.Key("rf-dlg-mode"), tl(toggleTxt)).Clicked() {
							a.rf.pasteOpen = !a.rf.pasteOpen
							a.rf.loginErr = ""
							if !a.rf.pasteOpen && a.rf.wv == nil {
								a.rfStartWebLogin()
							}
						}
					}
					if iconButton(c.Key("rf-dlg-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
						a.rfCloseLoginDialog()
					}
				})
				ui.Box(c).Height(1).Background(pal.hairline)

				if a.rf.pasteOpen || a.rf.wv == nil {
					ui.Column(c.Key("rf-paste-pane")).Grow(1).MinHeight(0).Center().Padding(24).Gap(12).Children(func() {
						ui.Text(c, tl("粘贴 Read Frog 会话 Token 或 Cookie")).FontSize(14).FontWeight(600).TextColor(pal.strong)
						ui.Text(c, tl("可在已登录 Read Frog 的浏览器开发者工具中复制 better-auth.session_token 的值")).
							FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)
						ui.Row(c).FillWidth().Height(36).PaddingX(10).Radius(8).AlignItems(ui.Center).
							Background(pal.searchTint).Border(1, pal.searchBorder).Children(func() {
							in := ui.TextInputBase(c.Key("rf-token-in"), &a.rf.tokenDraft).Bind(&a.rf.tokenBox).
								Grow(1).MinWidth(0).Placeholder(tl("better-auth.session_token=...")).FontSize(12).Label(tl("Read Frog Token 输入框"))
							if in.Submitted() {
								a.rfImportToken(a.rf.tokenDraft)
							}
						})
						if a.rf.loginErr != "" {
							ui.Text(c, tl(a.rf.loginErr)).FontSize(12).TextColor(pal.accent).TextAlign(ui.Center)
						}
						ui.Row(c).Gap(8).Children(func() {
							btnLbl := onOff(a.rf.checking, "验证中…", "确认登录")
							b := ui.Button(c.Key("rf-token-submit"), tl(btnLbl))
							if a.rf.checking {
								b.Disabled(true)
							} else if b.Clicked() {
								a.rfImportToken(a.rf.tokenDraft)
							}
						})
					})
				} else {
					ui.Column(c.Key("rf-web-pane")).Grow(1).MinHeight(0).Children(func() {
						ui.WebView(c.Key("rf-login-wv"), a.rf.wv).Grow(1).FillWidth()
						ui.Box(c).Height(1).Background(pal.hairline)
						ui.Row(c.Key("rf-web-foot")).Height(38).PaddingX(14).Gap(8).AlignItems(ui.Center).Children(func() {
							hint := "在上方完成登录后会自动保存账号并关闭窗口"
							if a.rf.loginErr != "" {
								hint = a.rf.loginErr
							}
							ui.Text(c, tl(hint)).FontSize(11.5).TextColor(pal.muted).Grow(1).SingleLine()
							if ui.Button(c.Key("rf-web-reload"), tl("刷新页面")).Clicked() {
								a.rfStartWebLogin()
							}
						})
					})
				}
			})
		})
	})
	if !open && a.rf.loginOpen {
		a.rfCloseLoginDialog()
	}
}

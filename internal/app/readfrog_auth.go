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
	session         readfrog.SessionData
	account         *readfrog.AccountInfo
	hosted          *readfrog.HostedStatus
	usage           *readfrog.TranscriptUsage
	subTranslate    bool
	cloudTranscribe bool

	checking  bool
	checkGen  int
	statusMsg string

	loginOpen  bool
	pasteOpen  bool
	loginErr   string
	tokenDraft string
	tokenBox   ui.Handle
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

func (a *app) rfLoggedIn() bool {
	return strings.TrimSpace(a.rf.session.SessionToken) != ""
}

func (a *app) rfCanUseHostedTranslate() bool {
	return a.rfLoggedIn()
}

func (a *app) rfCanUseCloudTranscribe() bool {
	return a.rfLoggedIn() && a.rf.cloudTranscribe
}

func (a *app) rfSyncAISubFields() {
	a.aiSub.cfg.ReadFrogToken = strings.TrimSpace(a.rf.session.SessionToken)
	a.aiSub.cfg.ReadFrogModel = strings.TrimSpace(a.rf.session.SelectedModel)
}

func (a *app) initReadFrog() {
	if a == nil {
		return
	}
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
		return "未登录，登录后可使用 Read Frog 账号额度翻译字幕及云端音频转录"
	}
	name := "Read Frog 用户"
	if a.rf.account != nil && a.rf.account.DisplayName() != "" {
		name = a.rf.account.DisplayName()
	}
	parts := []string{"已登录：" + name}
	if a.rf.hosted != nil {
		vs := a.rf.hosted.VideoSubtitles
		if vs.Normal.Available || vs.Advance.Available {
			parts = append(parts, "视频翻译额度可用")
		} else if vs.Normal.UnavailableReason != "" {
			parts = append(parts, "翻译状态："+vs.Normal.UnavailableReason)
		}
	}
	if a.rf.usage != nil && a.rf.usage.LimitMinutes > 0 {
		parts = append(parts, fmt.Sprintf("云端转录剩余 %d/%d 分钟", a.rf.usage.RemainingMinutes, a.rf.usage.LimitMinutes))
	}
	return strings.Join(parts, " · ")
}

func (a *app) readFrogSettingsRows(c *ui.Context, row func(string, string, func())) {
	row("Read Frog 账号", a.rfStatusSummary(), func() {
		ui.Row(c.Key("rf-acct-actions")).Wrap().Gap(6).Justify(ui.End).MaxWidth(260).Children(func() {
			loginLbl := onOff(a.rfLoggedIn(), "切换账号", "登录 Read Frog")
			if ui.Button(c.Key("rf-login-btn"), tl(loginLbl)).Clicked() {
				a.rfOpenLoginDialog()
			}
			if a.rfLoggedIn() {
				refLbl := onOff(a.rf.checking, "刷新中…", "刷新额度")
				b := ui.Button(c.Key("rf-refresh-btn"), tl(refLbl))
				if a.rf.checking {
					b.Disabled(true)
				} else if b.Clicked() {
					a.refreshReadFrogStatus(true)
				}
				if ui.Button(c.Key("rf-logout-btn"), tl("退出")).Clicked() {
					a.rfLogout()
				}
			}
		})
	})

	if a.rfLoggedIn() {
		type rfModelOpt struct {
			id    string
			label string
		}
		opts := []rfModelOpt{{id: "", label: "账号默认模型"}}
		if a.rf.hosted != nil {
			for _, m := range a.rf.hosted.Models {
				if !m.Available {
					continue
				}
				lbl := m.Name
				if m.Tier == "advance" {
					lbl += " (高级)"
				}
				opts = append(opts, rfModelOpt{id: m.ID, label: lbl})
			}
		}
		if len(opts) == 1 && a.rf.session.SelectedModel != "" {
			opts = append(opts, rfModelOpt{id: a.rf.session.SelectedModel, label: a.rf.session.SelectedModel})
		}
		labels := make([]string, len(opts))
		cur := opts[0].label
		for i, o := range opts {
			labels[i] = o.label
			if o.id == a.rf.session.SelectedModel {
				cur = o.label
			}
		}
		row("Read Frog 模型", "选择用于字幕翻译的 Read Frog 托管模型", func() {
			if trSelect(c.Key("rf-model"), &cur, labels).Width(170).Label(tl("Read Frog 托管模型")).Changed() {
				for _, o := range opts {
					if o.label == cur {
						a.rf.session.SelectedModel = o.id
						_ = readfrog.SaveSession(a.rfProfileDir(), a.rf.session)
						a.rfSyncAISubFields()
						break
					}
				}
			}
		})
		row("Read Frog 翻译自带字幕", "在 YouTube / B 站优先使用 Read Frog 账号额度翻译非中文字幕", func() {
			ui.Switch(c.Key("rf-sub-tr"), &a.rf.subTranslate).Label(tl("优先用 Read Frog 翻译自带字幕"))
		})
		row("Read Frog 无字幕云端转录", "当 YouTube / B 站视频没有自带字幕时，自动用 Read Frog 账号云端识别音频生成双语字幕", func() {
			ui.Switch(c.Key("rf-cloud-asr"), &a.rf.cloudTranscribe).Label(tl("无字幕自动启用 Read Frog 云端转录"))
		})
	}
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

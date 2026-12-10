package gui

import (
	"context"
	"fmt"
	"image/color"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/robinhoo1973/InkBridge/go/internal/browser"
)

// showCloudSettings is the single entry point for Amazon authorization and
// target selection. It never asks for an Amazon password or OTP: the browser
// handles login and the app watches the clipboard for the one-time redirect.
func (u *ui) showCloudSettings() {
	if u.svc.CloudAuthorized() {
		u.showCloudDevices()
		return
	}
	u.showCloudAuth()
}

func sectionHeader(icon fyne.Resource, iconBg color.Color, title, subtitle string) fyne.CanvasObject {
	bg := canvas.NewRectangle(iconBg)
	bg.CornerRadius = 15
	img := canvas.NewImageFromResource(icon)
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(36, 36))
	iconBox := container.NewGridWrap(fyne.NewSize(60, 60),
		container.NewStack(bg, container.NewCenter(img)))
	t := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	t.SizeName = theme.SizeNameHeadingText
	s := widget.NewLabel(subtitle)
	s.Wrapping = fyne.TextWrapWord
	s.Importance = widget.LowImportance
	return container.NewBorder(nil, nil, iconBox, nil, vCenter(container.NewVBox(t, s)))
}

func cloudHeader(title, subtitle string) fyne.CanvasObject {
	return sectionHeader(statusIcon("cloud", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}), hex("#0b3a5b"), title, subtitle)
}

// sectionTitle gives each panel a small icon + heading so the three
// connection dialogs share one visual grammar instead of bare bold labels.
func sectionTitle(icon fyne.Resource, text string) fyne.CanvasObject {
	img := canvas.NewImageFromResource(icon)
	img.FillMode = canvas.ImageFillContain
	img.SetMinSize(fyne.NewSize(18, 18))
	label := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	return container.NewHBox(
		container.NewCenter(container.NewGridWrap(fyne.NewSize(20, 20), img)),
		container.NewCenter(label),
	)
}

func cloudAccent() color.NRGBA {
	return color.NRGBA{R: 0x38, G: 0xbd, B: 0xf8, A: 0xff}
}

func cloudPanel(content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	bg.CornerRadius = 10
	return container.NewStack(bg, container.NewPadded(content))
}

// authBrowserSession is the common surface of the Chromium DevTools session
// and the Safari AppleScript fallback.
type authBrowserSession interface {
	WaitForURL(context.Context, func(string) bool) (string, error)
	Close() error
}

func (u *ui) showCloudAuth() {
	u.cloudAuthMu.Lock()
	if u.cloudAuthOpen {
		u.cloudAuthMu.Unlock()
		u.setStatus("Amazon 登录窗口已打开，请继续完成登录")
		return
	}
	u.cloudAuthOpen = true
	u.cloudAuthMu.Unlock()
	releaseAuth := func() {
		u.cloudAuthMu.Lock()
		u.cloudAuthOpen = false
		u.cloudAuthMu.Unlock()
	}
	authURL, err := u.svc.StartCloudAuth()
	if err != nil {
		releaseAuth()
		showErrorDialog(err, u.win)
		return
	}

	status := widget.NewLabel("点击下方按钮，用浏览器登录 Amazon。")
	status.Wrapping = fyne.TextWrapWord
	status.Importance = widget.LowImportance
	statusBox := cloudPanel(status)
	redirect := widget.NewEntry()
	redirect.SetPlaceHolder("授权后的完整地址会自动填入")

	var dlg *dialog.CustomDialog
	var finish *widget.Button
	var finishing, done, armed atomic.Bool
	var lastTried atomic.Value
	var session authBrowserSession
	var cancelWait context.CancelFunc
	var cancelFinish context.CancelFunc
	// safariCtx is canceled when the auth dialog closes. OpenSafari launches
	// on a goroutine (it snapshots tabs before navigating), so a hanging
	// Automation prompt would otherwise navigate Safari after the user has
	// already cancelled the login.
	safariCtx, cancelSafari := context.WithCancel(context.Background())
	var stepper *cloudStepper
	// The dialog's SetOnClosed callback is not invoked when the whole app
	// exits, so shutdown needs its own handle on the browser session.
	u.authCleanup = func() {
		done.Store(true)
		if cancelWait != nil {
			cancelWait()
			cancelWait = nil
		}
		if cancelFinish != nil {
			cancelFinish()
			cancelFinish = nil
		}
		cancelSafari()
		if session != nil {
			_ = session.Close()
			session = nil
		}
	}
	cleanupBrowser := func() {
		u.authCleanup = nil
		done.Store(true)
		if cancelWait != nil {
			cancelWait()
			cancelWait = nil
		}
		if cancelFinish != nil {
			// Closing the dialog must also stop an in-flight code exchange;
			// otherwise a late success would reopen device selection over the
			// user's next screen.
			cancelFinish()
			cancelFinish = nil
		}
		// Stop an OpenSafari goroutine that is still waiting on the Automation
		// prompt before it navigates after the dialog was closed.
		cancelSafari()
		if session != nil {
			// Close kills the browser tree and retries RemoveAll for up to two
			// seconds; never run that on the Fyne goroutine. Its error means
			// the temp profile (with Amazon cookies) may remain on disk, so
			// surface it instead of discarding it.
			sess := session
			session = nil
			u.browserWG.Add(1)
			go func() {
				defer u.browserWG.Done()
				if err := sess.Close(); err != nil && !u.isClosed() {
					fyne.Do(func() { u.setStatus("清理浏览器临时目录失败：%s", err) })
				}
			}()
		}
	}

	// dropSession retires a browser whose watcher has already returned. The
	// next "打开登录页" click must start a fresh monitored browser instead of
	// hitting the "already open" branch forever.
	dropSession := func(sess authBrowserSession) {
		if sess == nil {
			return
		}
		if session == sess {
			session = nil
			if cancelWait != nil {
				cancelWait()
				cancelWait = nil
			}
		}
		u.browserWG.Add(1)
		go func() {
			defer u.browserWG.Done()
			_ = sess.Close()
		}()
	}

	connect := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || !isAmazonAuthRedirect(raw) {
			status.SetText("地址无效：需要包含 authorization_code 的 Amazon 回跳链接。")
			return
		}
		if !finishing.CompareAndSwap(false, true) {
			return
		}
		if stepper != nil {
			stepper.Advance(2)
		}
		status.SetText("正在验证并保存…")
		finish.Disable()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cancelFinish = cancel
		go func() {
			defer cancel()
			err := u.svc.FinishCloudAuth(ctx, raw)
			fyne.Do(func() {
				if done.Load() || u.isClosed() {
					return
				}
				if err != nil {
					finishing.Store(false)
					if stepper != nil {
						stepper.Fail(2)
					}
					if isAmazonAuthRedirect(redirect.Text) {
						finish.Enable()
					} else {
						finish.Disable()
					}
					// The authorization code was rejected, so the watcher is
					// already gone. Retire the browser so the user can start
					// a fresh login instead of seeing "already open".
					dropSession(session)
					status.SetText("连接失败：" + err.Error())
					return
				}
				done.Store(true)
				if stepper != nil {
					stepper.Complete()
				}
				cleanupBrowser()
				releaseAuth()
				if dlg != nil {
					dlg.Hide()
				}
				u.updateCloudChip()
				u.notify("Kindle 云端已连接", "正在选择云端投送设备。")
				u.showCloudDevices()
			})
		}()
	}

	armClipboard := func() {
		// Ignore whatever was already on the clipboard: a previous
		// authorization URL must not connect this new PKCE session.
		if current := strings.TrimSpace(u.app.Clipboard().Content()); current != "" {
			lastTried.Store(current)
		}
		armed.Store(true)
	}
	// Last-resort path when no monitored browser can be started: open the
	// system browser and watch the clipboard for the redirect.
	openDefaultBrowserFallback := func() {
		if parsed, err := url.Parse(authURL); err == nil {
			_ = u.app.OpenURL(parsed)
			armClipboard()
		}
	}

	var showManual func(string)
	open := widget.NewButtonWithIcon("打开 Amazon 登录页", theme.LoginIcon(), func() {
		if session != nil {
			// Do not open the default browser: the monitored browser may
			// differ, and a second login session would never be watched.
			status.SetText("登录浏览器已打开，请回到该窗口完成登录；若窗口已关闭，请使用下方手动粘贴。")
			return
		}
		watch := func(sess authBrowserSession) {
			session = sess
			if stepper != nil {
				stepper.Advance(1)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancelWait = cancel
			go func() {
				redirectURL, err := sess.WaitForURL(ctx, isAmazonAuthRedirect)
				if err != nil {
					fyne.Do(func() {
						if done.Load() {
							return
						}
						dropSession(sess)
						if _, ok := sess.(*browser.SafariSession); ok {
							showManual("Safari 读取失败。请到 系统设置 > 隐私与安全性 > 自动化 允许 InkBridge 控制 Safari，或手动粘贴回跳链接。")
							// OpenSafari can report success even when the
							// actual `open` launch failed. Give the user a
							// browser and the clipboard path instead of
							// stranding them on an Automation-permission hint.
							openDefaultBrowserFallback()
						} else {
							showManual("未自动检测到回跳链接，请手动粘贴。")
						}
					})
					return
				}
				fyne.Do(func() {
					if done.Load() {
						return
					}
					redirect.SetText(redirectURL)
					status.SetText("已检测到授权链接，正在连接…")
					connect(redirectURL)
				})
			}()
		}
		status.SetText("正在打开登录浏览器…")
		sess, err := browser.Open(context.Background(), authURL)
		if err == nil {
			status.SetText("浏览器已打开。请完成 Amazon 登录，App 会自动连接。")
			watch(sess)
			return
		}
		if browser.SafariAvailable() {
			status.SetText("正在打开 Safari…")
			safari, safariErr := browser.OpenSafari(safariCtx, authURL)
			if safariErr == nil {
				status.SetText("Safari 已打开。若系统询问，请允许 InkBridge 控制 Safari；App 会自动读取回跳地址。")
				watch(safari)
				return
			}
			showManual("打开 Safari 失败：" + safariErr.Error())
			// Still give the user a browser and the clipboard watcher; the
			// manual box alone leaves no Amazon login page on screen.
			openDefaultBrowserFallback()
			return
		}
		// No Chromium and no usable Safari automation: fall back to the
		// system browser and the manual paste path.
		showManual("无法自动启动登录浏览器。请手动打开链接并粘贴回跳地址。")
		openDefaultBrowserFallback()
	})
	open.Importance = widget.HighImportance

	copyURL := widget.NewButtonWithIcon("复制授权链接", theme.ContentCopyIcon(), func() {
		u.app.Clipboard().SetContent(authURL)
		armClipboard()
		status.SetText("授权链接已复制。登录后复制回跳链接，App 会自动读取。")
	})
	copyURL.Importance = widget.LowImportance

	paste := widget.NewButtonWithIcon("从剪贴板粘贴", theme.ContentPasteIcon(), func() {
		if text := strings.TrimSpace(u.app.Clipboard().Content()); isAmazonAuthRedirect(text) {
			redirect.SetText(text)
			status.SetText("已读取剪贴板，点击“完成连接”。")
		} else {
			status.SetText("剪贴板中没有 Amazon 授权回跳链接。")
		}
	})
	paste.Importance = widget.LowImportance

	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	closeBtn.Importance = widget.LowImportance

	finish = widget.NewButtonWithIcon("完成连接", theme.ConfirmIcon(), func() {
		connect(redirect.Text)
	})
	finish.Importance = widget.HighImportance
	finish.Disable()
	redirect.OnChanged = func(text string) {
		if !finishing.Load() {
			if isAmazonAuthRedirect(strings.TrimSpace(text)) {
				finish.Enable()
			} else {
				finish.Disable()
			}
		}
	}
	readSafari := widget.NewButtonWithIcon("从 Safari 读取地址", theme.ViewRefreshIcon(), func() {
		go func() {
			raw, err := browser.ReadSafariAuthURL(context.Background())
			fyne.Do(func() {
				if done.Load() {
					return
				}
				if err != nil {
					status.SetText("读取 Safari 失败。请到 系统设置 > 隐私与安全性 > 自动化 允许 InkBridge 控制 Safari。")
					return
				}
				if raw == "" {
					status.SetText("Safari 当前页面没有授权码，请完成登录后立即点击。")
					return
				}
				redirect.SetText(raw)
				status.SetText("已读取 Safari 地址，正在连接…")
				connect(raw)
			})
		}()
	})
	readSafari.Importance = widget.LowImportance
	fallbackButtons := []fyne.CanvasObject{copyURL, paste}
	if browser.SafariAvailable() {
		fallbackButtons = append(fallbackButtons, readSafari)
		automation := widget.NewButtonWithIcon("Safari 自动化设置", theme.SettingsIcon(), func() {
			if parsed, err := url.Parse("x-apple.systempreferences:com.apple.preference.security?Privacy_Automation"); err == nil {
				_ = u.app.OpenURL(parsed)
			}
		})
		automation.Importance = widget.LowImportance
		fallbackButtons = append(fallbackButtons, automation)
	}
	fallbackBox := container.NewVBox(
		widget.NewLabelWithStyle("手动粘贴（仅自动登录失败时使用）", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		redirect,
		container.NewHBox(fallbackButtons...),
		container.NewGridWithColumns(1, finish),
	)
	fallbackBox.Hide()
	manualToggle := widget.NewButton("浏览器无法打开？手动粘贴", func() {
		showManual("请在浏览器登录后，把回跳链接粘贴到下面。")
	})
	manualToggle.Importance = widget.LowImportance
	showManual = func(message string) {
		if done.Load() {
			return
		}
		if message != "" {
			status.SetText(message)
		}
		if stepper != nil {
			stepper.Advance(1)
		}
		fallbackBox.Show()
		manualToggle.Hide()
		// The dialog is created at its final (manual-fallback) height before
		// Show. Resizing a visible dialog leaves Fyne 2.8.3 overlay hit
		// rectangles stale, so the newly laid-out buttons would not click.
	}

	stepper = newCloudStepper()
	stepper.Advance(0)
	note := widget.NewLabel("只在本机保存设备凭据；不保存 Amazon 密码、验证码或 Cookie。自动登录使用临时浏览器配置；授权窗口只检查剪贴板中的 Amazon 回跳链接。")
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance

	accent := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	accent.SetMinSize(fyne.NewSize(1, 3))
	top := container.NewBorder(nil, nil, nil, closeBtn,
		cloudHeader("连接 Kindle 云端", "一次授权，之后可把微信读书书目直接投送到 Kindle。"))
	scroll := container.NewVScroll(container.NewVBox(
		accent,
		top,
		cloudPanel(stepper.Object()),
		container.NewGridWithColumns(1, open),
		container.NewGridWithColumns(1, manualToggle),
		statusBox,
		fallbackBox,
		note,
	))
	scroll.SetMinSize(fyne.NewSize(620, 420))
	content := container.NewPadded(scroll)
	dlg = dialog.NewCustomWithoutButtons("", content, u.win)
	// Size for the expanded manual-fallback form up front; the dialog must
	// never be resized after Show (Fyne overlay hit-test bug).
	dlg.Resize(fyne.NewSize(660, 600))
	dlg.SetOnClosed(func() {
		done.Store(true)
		cleanupBrowser()
		releaseAuth()
	})
	dlg.Show()

	// Amazon redirects back to its own Send to Kindle page, so the browser
	// cannot call a localhost callback. Watching the clipboard removes the
	// manual URL chore while keeping the one-time code local.
	go func() {
		tick := time.NewTicker(600 * time.Millisecond)
		defer tick.Stop()
		for range tick.C {
			if done.Load() {
				return
			}
			fyne.Do(func() {
				if done.Load() || finishing.Load() || !armed.Load() {
					return
				}
				text := strings.TrimSpace(u.app.Clipboard().Content())
				if !isAmazonAuthRedirect(text) {
					return
				}
				if prev, _ := lastTried.Load().(string); prev == text {
					return
				}
				lastTried.Store(text)
				redirect.SetText(text)
				status.SetText("已读取授权链接，正在连接…")
				connect(text)
			})
		}
	}()
}

func (u *ui) showCloudDevices() {
	status := widget.NewLabel("正在读取 Amazon 设备列表…")
	status.Wrapping = fyne.TextWrapWord
	status.Importance = widget.LowImportance
	accountName := widget.NewLabel("正在读取已保存账号…")
	accountName.Wrapping = fyne.TextWrapWord
	accountName.Importance = widget.LowImportance
	accountMeta := widget.NewLabel("")
	accountMeta.Wrapping = fyne.TextWrapWord
	accountMeta.Importance = widget.LowImportance
	noArchive := widget.NewLabel("投送方式：NoArchive · 云端仅在 USB 未连接时可用")
	noArchive.Wrapping = fyne.TextWrapWord
	noArchive.Importance = widget.LowImportance
	noArchive.SizeName = theme.SizeNameCaptionText
	accountBox := cloudPanel(container.NewVBox(
		sectionTitle(theme.AccountIcon(), "授权账号"),
		cloudInfoRow(theme.AccountIcon(), accountName),
		cloudInfoRow(theme.InfoIcon(), accountMeta),
		cloudInfoRow(theme.InfoIcon(), noArchive),
	))
	var dlg *dialog.CustomDialog
	var cancelFetch context.CancelFunc
	closed := false
	closeBtn := widget.NewButtonWithIcon("", theme.CancelIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
	})
	closeBtn.Importance = widget.LowImportance
	reauthorize := widget.NewButtonWithIcon("重新授权", theme.LoginIcon(), func() {
		if dlg != nil {
			dlg.Hide()
		}
		u.showCloudAuth()
	})
	reauthorize.Importance = widget.LowImportance
	accent := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	accent.SetMinSize(fyne.NewSize(1, 3))
	top := container.NewBorder(nil, nil, nil, closeBtn,
		cloudHeader("Kindle 云端", "已授权 · 选择投送设备"))
	inner := container.NewVBox(accent, top, accountBox, status, reauthorize)
	content := container.NewPadded(inner)
	dlg = dialog.NewCustomWithoutButtons("", content, u.win)
	// Reserve the final device-list height before Show; resizing after Show
	// breaks button hit-testing in Fyne 2.8.3.
	dlg.Resize(fyne.NewSize(620, 520))
	dlg.SetOnClosed(func() {
		closed = true
		if cancelFetch != nil {
			cancelFetch()
			cancelFetch = nil
		}
	})
	dlg.Show()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	cancelFetch = cancel
	go func() {
		defer cancel()
		info, accountErr := u.svc.CloudAccount()
		fyne.Do(func() {
			if closed || u.isClosed() {
				return
			}
			if accountErr != nil {
				accountName.SetText("未找到已保存的 Amazon 账号。")
				accountMeta.SetText("")
			} else {
				name := info.AccountName
				if name == "" {
					name = "已授权 Amazon 账号"
				}
				region := info.HomeRegion
				if region == "" {
					region = "未知区域"
				}
				accountName.SetText("Amazon 账号：" + name)
				accountMeta.SetText(fmt.Sprintf("区域 %s · 本机授权凭据尾号 …%s（非 Kindle 序列号）", region, serialSuffix(info.Serial)))
			}
		})
		devices, err := u.svc.CloudDevices(ctx)
		fyne.Do(func() {
			if closed || u.isClosed() {
				return
			}
			if err != nil {
				status.SetText("读取设备失败：" + err.Error())
				return
			}
			if len(devices) == 0 {
				status.SetText("该 Amazon 账户没有可用设备。")
				return
			}
			labels := make([]string, 0, len(devices))
			labelCount := map[string]int{}
			for _, d := range devices {
				label := fmt.Sprintf("%s  ·  …%s", d.Name, serialSuffix(d.Serial))
				labelCount[label]++
				if n := labelCount[label]; n > 1 {
					label = fmt.Sprintf("%s (%d)", label, n)
				}
				labels = append(labels, label)
			}
			current := -1
			target := u.svc.CloudTarget()
			if target != "" {
				for i, d := range devices {
					if d.Serial == target {
						current = i
						break
					}
				}
				if current < 0 {
					for i, d := range devices {
						if strings.Contains(d.Serial, target) || strings.Contains(d.Name, target) {
							current = i
							break
						}
					}
				}
			}
			choice := widget.NewRadioGroup(labels, nil)
			if current >= 0 {
				choice.SetSelected(labels[current])
			}
			save := widget.NewButtonWithIcon("保存", theme.ConfirmIcon(), func() {
				if choice.Selected == "" {
					status.SetText("请选择一台 Kindle。")
					return
				}
				idx := -1
				for i, label := range labels {
					if label == choice.Selected {
						idx = i
						break
					}
				}
				if idx < 0 {
					return
				}
				if err := u.svc.SetCloudTarget(devices[idx].Serial); err != nil {
					status.SetText("保存失败：" + err.Error())
					return
				}
				u.updateCloudChip()
				if dlg != nil {
					dlg.Hide()
				}
				u.notify("云端投送设备已保存", devices[idx].Name)
				// Old ledger rows belong to the previous target. Re-read them
				// so a card is not still shown as sent to the new device.
				if u.jobsBusy() {
					u.setStatus("已保存云端设备：%s；任务完成后刷新投送状态", devices[idx].Name)
					return
				}
				u.setStatus("已切换云端设备：%s；正在刷新投送状态…", devices[idx].Name)
				u.refreshCatalog(true)
			})
			save.Importance = widget.HighImportance
			if current >= 0 {
				status.SetText("当前投送设备：" + devices[current].Name + "；更换后点击保存。")
			} else {
				status.SetText("尚未选择投送设备；选择后点击保存。")
			}
			choiceScroll := container.NewVScroll(choice)
			choiceScroll.SetMinSize(fyne.NewSize(560, 200))
			inner.Objects = []fyne.CanvasObject{
				accent,
				top,
				accountBox,
				status,
				sectionTitle(statusIcon("kindlecloud", color.NRGBA{R: 0x0b, G: 0x3a, B: 0x5b, A: 0xff}), "投送设备"),
				choiceScroll,
				container.NewHBox(reauthorize, save),
			}
			inner.Refresh()
			// The dialog was sized for this list before Show(); resizing a
			// visible dialog would leave its buttons unclickable.
		})
	}()
}

func serialSuffix(serial string) string {
	// The target may be a user-configurable device name, so slice runes, not
	// bytes, to avoid splitting a multi-byte UTF-8 character.
	r := []rune(serial)
	if len(r) <= 4 {
		return serial
	}
	return string(r[len(r)-4:])
}

func isAmazonAuthRedirect(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "authorization_code=") &&
		strings.Contains(lower, "amazon.") &&
		(strings.Contains(lower, "sendtokindle") || strings.Contains(lower, "amazon.com/gp/"))
}

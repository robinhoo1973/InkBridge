package weread

import "strings"

// APIHelp is shown when WeRead rejects login because the private API/Skill is
// not enabled on the account. Keep the steps identical to the desktop app.
const APIHelp = `微信读书 API 未开启。请先在手机端开通，再回来重新扫码：

1. 打开微信读书 App。
2. 进入「我 → 设置 → 微信读书 Skill」。
3. 点击「获取 API Key」，确认已生成（以 wrk 开头）。
4. 也可在浏览器打开 https://weread.qq.com/r/weread-skills 查看说明。
5. 若仍失败，先退出电脑版微信，再重新扫码。

提示：API Key 属于个人凭证，不要发给他人。`

// APIDisabled reports whether login output indicates the WeRead Skill/API has
// not been enabled.
func APIDisabled(text string) bool {
	t := strings.ToLower(text)
	for _, key := range []string{
		"api未开启", "api 未开启", "api未开通", "api 未开通",
		"api没有打开", "api 没有打开", "api未启用", "api 未启用",
		"接口未开启", "接口未开通", "未返回官方 api key",
	} {
		if strings.Contains(t, key) {
			return true
		}
	}
	if strings.Contains(t, "api key") {
		for _, key := range []string{"no api key", "missing", "not set", "not found", "not configured", "未"} {
			if strings.Contains(t, key) {
				return true
			}
		}
	}
	if strings.Contains(t, "api") || strings.Contains(t, "skill") {
		for _, key := range []string{"未开启", "未开通", "未启用", "未激活", "not enabled", "disabled"} {
			if strings.Contains(t, key) {
				return true
			}
		}
	}
	return false
}

// LoginFailureHelp appends APIHelp when the failure is an API-disabled error.
func LoginFailureHelp(detail string) string {
	text := strings.TrimSpace(detail)
	if APIDisabled(text) {
		if text == "" {
			return APIHelp
		}
		return text + "\n\n" + APIHelp
	}
	return text
}

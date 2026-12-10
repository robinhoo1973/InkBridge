package omni

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	we "github.com/robinhoo1973/go-weread"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

const mobileUserAgent = "WeRead/2.1.2 WRBrand/Onyx wr_eink Dalvik/2.1.0 (Linux; U; Android 11; BOOX Build/onyx)"

// DeleteAnnotation removes one WeRead highlight and/or private thought. A
// merged highlight+note is returned by the read API with the bookmark ID, so
// the review is located by text/range before deleting the bookmark.
func DeleteAnnotation(ctx context.Context, session *weread.Session, b *model.Book, a model.Annotation) error {
	if session == nil {
		return fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	client, err := mobileClient()
	if err != nil {
		return err
	}
	if a.Note != "" || (a.Kind == "note" && a.Text == "") {
		reviewIDs, err := findReviewIDs(session, b.BookID, a)
		if err != nil {
			return err
		}
		if len(reviewIDs) == 0 && a.Kind == "note" && a.Text == "" && a.RemoteID != "" {
			reviewIDs = []string{a.RemoteID}
		}
		for _, id := range reviewIDs {
			if err := deleteReview(ctx, client, id); err != nil {
				return err
			}
		}
	}
	if a.Text != "" && a.RemoteID != "" {
		if err := mobilePost(ctx, client, "/book/removeBookmark", map[string]any{"bookmarkIds": []string{a.RemoteID}}); err != nil {
			return err
		}
	}
	return nil
}

func deleteReview(ctx context.Context, c *we.MobileClient, reviewID string) error {
	return mobilePost(ctx, c, "/review/delete", map[string]any{"reviewId": reviewID})
}

func mobileClient() (*we.MobileClient, error) {
	creds, err := we.LoadCredentials("")
	if err != nil {
		return nil, fmt.Errorf("微信读书未登录: %w", err)
	}
	client, err := we.NewMobileClient(*creds)
	if err != nil {
		return nil, err
	}
	client.CredentialsPath = we.CredentialsPath()
	return client, nil
}

func findReviewIDs(session *weread.Session, bookID string, a model.Annotation) ([]string, error) {
	reviews, err := session.Reviews(bookID)
	if err != nil {
		return nil, err
	}
	wantNote := strings.TrimSpace(a.Note)
	wantText := strings.TrimSpace(a.Text)
	var out []string
	for _, r := range reviews {
		if r.ReviewID == "" {
			continue
		}
		if wantNote != "" {
			if strings.TrimSpace(r.Content) != wantNote {
				continue
			}
		}
		if wantText != "" && strings.TrimSpace(r.Abstract) != "" && strings.TrimSpace(r.Abstract) != wantText {
			continue
		}
		if a.Range != "" && r.Range != "" && r.Range != a.Range {
			continue
		}
		out = append(out, r.ReviewID)
	}
	return out, nil
}

func mobilePost(ctx context.Context, c *we.MobileClient, path string, body any) error {
	err := mobilePostOnce(ctx, c, path, body)
	if err == nil {
		return nil
	}
	if !strings.Contains(err.Error(), "HTTP 401") && !strings.Contains(err.Error(), "code=-2012") {
		return err
	}
	if _, refreshErr := c.Refresh(ctx); refreshErr != nil {
		return err
	}
	return mobilePostOnce(ctx, c, path, body)
}

func mobilePostOnce(ctx context.Context, c *we.MobileClient, path string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = "https://i.weread.qq.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", mobileUserAgent)
	req.Header.Set("baseapi", "30")
	req.Header.Set("appver", "2.1.2.10245900")
	req.Header.Set("basever", "2.1.2.10245900")
	req.Header.Set("osver", "11")
	req.Header.Set("channelId", "900")
	req.Header.Set("vid", c.Credentials.VID)
	req.Header.Set("accessToken", c.Credentials.AccessToken)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env struct {
		Code   int    `json:"errCode"`
		Msg    string `json:"errMsg"`
		ErrCde int    `json:"errcode"`
	}
	_ = json.Unmarshal(raw, &env)
	code := env.Code
	if code == 0 {
		code = env.ErrCde
	}
	if resp.StatusCode != http.StatusOK || code != 0 {
		return fmt.Errorf("微信读书删除失败 %s: HTTP %d code=%d %s", path, resp.StatusCode, code, env.Msg)
	}
	return nil
}

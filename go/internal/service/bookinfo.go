package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// BookInfoTTL keeps the intro and catalog metadata stable while still
// refreshing occasionally. The detail page never triggers a note pull.
const BookInfoTTL = 7 * 24 * time.Hour

func (a *App) bookInfoPath(bookID string) (string, error) {
	id := strings.TrimSpace(bookID)
	if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return "", fmt.Errorf("书籍 ID 无效")
	}
	return filepath.Join(a.Paths.StateDir, "bookinfo", id+".json"), nil
}

// CachedBookInfo reads the last successfully fetched catalog detail. Missing
// cache is not an error.
func (a *App) CachedBookInfo(b *model.Book) (*model.BookInfo, error) {
	if b == nil {
		return nil, nil
	}
	if data, ok, err := a.loadBookInfoCache(b.BookID); err == nil && ok {
		var info model.BookInfo
		if err := json.Unmarshal(data, &info); err != nil {
			return nil, fmt.Errorf("书籍简介缓存损坏: %w", err)
		}
		return &info, nil
	}
	path, err := a.bookInfoPath(b.BookID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var info model.BookInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("书籍简介缓存损坏: %w", err)
	}
	// One-shot migration of the legacy JSON cache.
	_ = a.saveBookInfoCache(b.BookID, &info, info.FetchedAt)
	return &info, nil
}

// BookInfoFresh reports whether a cached detail is still within the TTL.
func BookInfoFresh(info *model.BookInfo, now time.Time) bool {
	if info == nil || info.FetchedAt <= 0 {
		return false
	}
	age := now.Sub(time.Unix(info.FetchedAt, 0))
	return age >= 0 && age < BookInfoTTL
}

// RefreshBookInfo fetches one read-only /web/book/info request and caches it.
// It never pulls notes, uploads, or rebuilds files.
func (a *App) RefreshBookInfo(ctx context.Context, b *model.Book) (*model.BookInfo, error) {
	if b == nil {
		return nil, fmt.Errorf("没有选中的书")
	}
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书未登录")
	}
	ch := make(chan struct {
		info *model.BookInfo
		err  error
	}, 1)
	go func() {
		info, err := weread.FetchBookInfo(session, b.BookID)
		if err == nil && ctx.Err() != nil {
			// The caller already timed out or moved to another book. Do not
			// publish a cache entry that contradicts the displayed error.
			err = ctx.Err()
		}
		if err == nil {
			info.FetchedAt = time.Now().Unix()
			if path, pathErr := a.bookInfoPath(b.BookID); pathErr == nil {
				if err := writeBookInfoCache(path, info); err != nil {
					// A cache write failure must not hide an otherwise valid
					// detail page.
					_ = err
				}
			}
			_ = a.saveBookInfoCache(b.BookID, info, info.FetchedAt)
		}
		ch <- struct {
			info *model.BookInfo
			err  error
		}{info, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.info, r.err
	}
}

func writeBookInfoCache(path string, info *model.BookInfo) error {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Two detail fetches for the same book can finish together (close/reopen
	// while a slow request is in flight). A unique temp name keeps them from
	// truncating each other's file before the rename.
	tmp, err := os.CreateTemp(dir, ".bookinfo-*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

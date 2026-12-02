package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robinhoo1973/InkBridge/go/internal/epub"
	"github.com/robinhoo1973/InkBridge/go/internal/kindle"
	"github.com/robinhoo1973/InkBridge/go/internal/model"
	"github.com/robinhoo1973/InkBridge/go/internal/util"
	"github.com/robinhoo1973/InkBridge/go/internal/weread"
)

// KindleProgressPlan is the confirmation payload shown before a cloud write.
type KindleProgressPlan struct {
	Book       *model.Book
	Mapped     kindle.MappedProgress
	Target     weread.CloudProgress
	Current    *weread.CloudProgress
	WriteState weread.ProgressWriteState
}

// KindleProgressPlan maps the Kindle sidecar position to a WeRead progress
// record. It performs only reads (sidecar, AZW3, EPUB index, chapter list,
// reader state, current cloud progress).
func (a *App) KindleProgressPlan(ctx context.Context, b *model.Book) (*KindleProgressPlan, error) {
	if b == nil {
		return nil, fmt.Errorf("没有选中的书")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	if strings.TrimSpace(b.Shelf) == "" {
		return nil, fmt.Errorf("Kindle 上没有《%s》的 AZW3，无法读取阅读位置", b.Title)
	}
	if info, err := os.Stat(b.Shelf); err != nil || info.IsDir() {
		return nil, fmt.Errorf("Kindle 文件不存在: %s", b.Shelf)
	}
	position, err := kindle.ReadKindlePosition(b.Shelf)
	if err != nil {
		return nil, err
	}
	text, err := kindle.AZW3Text(b.Shelf)
	if err != nil {
		return nil, err
	}
	idx, err := a.bookIndex(b)
	if err != nil {
		return nil, err
	}
	mapped, err := kindle.MapKindlePosition(text, position, idx.Chapters)
	if err != nil {
		return nil, err
	}
	chapters, err := session.Chapters(b.BookID)
	if err != nil {
		return nil, fmt.Errorf("读取微信读书章节失败: %w", err)
	}
	uid, chapterIdx, err := matchCloudChapter(mapped, chapters, len(idx.Chapters))
	if err != nil {
		return nil, err
	}
	target := weread.CloudProgress{
		Progress:      mapped.Progress,
		ChapterUID:    uid,
		ChapterOffset: mapped.ChapterOffset,
		ChapterIndex:  chapterIdx,
		UpdateTime:    time.Now().Unix(),
		Finished:      mapped.Progress >= 100,
	}
	state, err := session.ReaderProgressState(b.BookID, uid)
	if err != nil {
		return nil, err
	}
	var current *weread.CloudProgress
	if cp, err := session.ReadingProgress(b.BookID); err == nil {
		current = cp
	}
	return &KindleProgressPlan{
		Book: b, Mapped: mapped, Target: target, Current: current, WriteState: state,
	}, nil
}

// PushKindleProgress writes the mapped position once and verifies it by
// reading the cloud record back. There is deliberately no retry: a mismatch
// stops and reports instead of overwriting again.
func (a *App) PushKindleProgress(ctx context.Context, b *model.Book, confirm bool) (*KindleProgressPlan, error) {
	if !confirm {
		return nil, weread.ErrProgressWriteConfirmationRequired
	}
	plan, err := a.KindleProgressPlan(ctx, b)
	if err != nil {
		return nil, err
	}
	if plan.Current != nil && sameProgress(*plan.Current, plan.Target) {
		return plan, fmt.Errorf("微信读书进度已是该位置，无需写入")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session := a.session()
	if session == nil {
		return nil, fmt.Errorf("微信读书登录态不可用，请先扫码登录")
	}
	// The mapper already extracted the text near the Kindle position; attach
	// it to the write state or the /web/book/read payload always sends sm:"".
	plan.WriteState.Summary = plan.Mapped.Summary
	if err := session.WriteCloudProgress(b.BookID, plan.Target, plan.WriteState, true); err != nil {
		return plan, err
	}
	readback, err := session.ReadingProgress(b.BookID)
	if err != nil {
		return plan, fmt.Errorf("进度已发送，但回读失败，未重试: %w", err)
	}
	plan.Current = readback
	if readback.ChapterUID != plan.Target.ChapterUID ||
		absInt(readback.ChapterOffset-plan.Target.ChapterOffset) > 3 ||
		absInt(readback.Progress-plan.Target.Progress) > 1 {
		return plan, fmt.Errorf("回读进度与写入不一致（云端 %d%% / 第 %d 章 / 偏移 %d），未重试",
			readback.Progress, readback.ChapterUID, readback.ChapterOffset)
	}
	return plan, nil
}

func (a *App) bookIndex(b *model.Book) (*epub.Index, error) {
	dirs := []string{}
	if b.CacheDir != "" {
		dirs = append(dirs, b.CacheDir)
	}
	dirs = append(dirs, filepath.Join(a.Paths.StateDir, "epub", b.BookID))
	for _, dir := range dirs {
		if idx, err := epub.LoadIndex(filepath.Join(dir, "epub-index.json")); err == nil && len(idx.Chapters) > 0 {
			return idx, nil
		}
		if b.EPUBPath != "" && filepath.Dir(b.EPUBPath) == dir {
			if idx, err := epub.Load(b.EPUBPath); err == nil && len(idx.Chapters) > 0 {
				return idx, nil
			}
		}
	}
	return nil, fmt.Errorf("缺少《%s》的章节索引，请先重新转换该书", b.Title)
}

func matchCloudChapter(m kindle.MappedProgress, chapters []map[string]any, epubChapters int) (int, int, error) {
	if len(chapters) == 0 {
		return 0, 0, fmt.Errorf("微信读书章节为空")
	}
	// The EPUB is generated from the same WeRead chapter list, so equal
	// lengths mean an EPUB index maps 1:1 onto the cloud list. A different
	// count means the builder skipped failed chapters; using the EPUB index
	// as a cloud index would then silently write a different chapter, so only
	// an unambiguous title match is accepted in that case.
	aligned := epubChapters > 0 && epubChapters == len(chapters)
	want := util.NormTitle(m.ChapterTitle)
	var matches []int
	for i, ch := range chapters {
		if want == "" || util.NormTitle(firstChapterTitle(ch)) != want {
			continue
		}
		if chapterUID(ch) > 0 {
			matches = append(matches, i)
		}
	}
	if len(matches) == 1 {
		i := matches[0]
		return chapterUID(chapters[i]), i, nil
	}
	if aligned && m.ChapterIndex >= 0 && m.ChapterIndex < len(chapters) {
		if uid := chapterUID(chapters[m.ChapterIndex]); uid > 0 {
			return uid, m.ChapterIndex, nil
		}
	}
	if len(matches) > 1 {
		return 0, 0, fmt.Errorf("微信读书章节标题不唯一，无法安全定位: %s", m.ChapterTitle)
	}
	return 0, 0, fmt.Errorf("无法匹配微信读书章节: %s", m.ChapterTitle)
}

func firstChapterTitle(ch map[string]any) string {
	for _, key := range []string{"title", "chapterTitle", "name"} {
		if v, ok := ch[key].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func chapterUID(ch map[string]any) int {
	for _, key := range []string{"chapterUid", "chapterId", "chapterUID"} {
		if v, ok := ch[key]; ok {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case string:
				var out int
				fmt.Sscan(n, &out)
				if out > 0 {
					return out
				}
			}
		}
	}
	return 0
}

func sameProgress(a, b weread.CloudProgress) bool {
	return a.ChapterUID == b.ChapterUID &&
		absInt(a.ChapterOffset-b.ChapterOffset) <= 1 &&
		absInt(a.Progress-b.Progress) <= 1
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

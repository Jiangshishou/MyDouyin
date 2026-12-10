package bili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAVToBVKnownVectors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		aid  int64
		want string
	}{
		{0, ""},
		{-5, ""},
		{2, "BV1xx411c7mD"},
		{10001, "BV1bx411c7us"},
		{170001, "BV17x411w7KC"},
		{80433022, "BV1GJ411x7h7"},
		{113128474134855, "BV15j48e5Eds"},
	}
	for _, tc := range cases {
		if got := AVToBV(tc.aid); got != tc.want {
			t.Errorf("AVToBV(%d) = %q, want %q", tc.aid, got, tc.want)
		}
	}
}

func TestAppRecommendSigningCookiesAndParsing(t *testing.T) {
	t.Parallel()
	var (
		gotUA     string
		gotCookie string
		gotQuery  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"BUVID3_TEST","b_4":"BUVID4_TEST"}}`))
		case "/x/v2/feed/index":
			gotUA = r.Header.Get("User-Agent")
			gotCookie = r.Header.Get("Cookie")
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"items": [
						{
							"card_goto": "banner",
							"title": "轮播广告跳过"
						},
						{
							"card_goto": "ad_av",
							"goto": "av",
							"param": "170001",
							"title": "商业推广跳过"
						},
						{
							"card_goto": "av",
							"goto": "av",
							"param": "80433022",
							"title": "App 推荐视频一",
							"cover": "//i0.hdslb.com/bfs/archive/cover1.jpg",
							"cover_left_text_1": "10.9万",
							"cover_left_text_2": "1.14万弹幕",
							"rcmd_reason_style": {"text": "超5万人点赞"},
							"args": {
								"aid": 80433022,
								"up_id": 546195,
								"up_name": "老番茄",
								"tid": 17,
								"tname": "单机游戏"
							},
							"player_args": {
								"aid": 80433022,
								"cid": 137649199,
								"duration": 213
							},
							"three_point_v2": [
								{"type": "watch_later", "title": "添加至稍后再看"},
								{
									"type": "dislike",
									"title": "不感兴趣",
									"reasons": [
										{"id": 1, "name": "恐怖血腥", "toast": "将减少相似内容推荐"},
										{"id": 3, "name": "频道:单机游戏", "toast": "将减少此类内容推荐"},
										{"id": 4, "name": "UP主:老番茄", "toast": "将不再推荐该UP主的视频"}
									]
								}
							]
						},
						{
							"goto": "av",
							"bvid": "BV1custom0001",
							"param": "2",
							"title": "带显式 BVID 视频",
							"cover": "http://i1.hdslb.com/bfs/archive/cover2.jpg",
							"cover_left_text_1": "8523观看",
							"cover_left_text_2": "--",
							"cover_right_text": "04:15",
							"rcmd_reason": "竖屏热播",
							"desc_button": {"text": "测试UP"},
							"args": {"up_id": 7788, "tid": 95, "tname": "数码"}
						}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return time.Unix(1735689600, 0) }
	c.SetSession(Session{
		SESSDATA:   "SESS_APP_1",
		BiliJCT:    "CSRF_1",
		DedeUserID: "9988",
	})

	videos, err := c.AppRecommend(context.Background(), 1, true)
	if err != nil {
		t.Fatalf("AppRecommend: %v", err)
	}
	if !strings.Contains(gotUA, "BiliDroid/8.0.0") {
		t.Fatalf("unexpected User-Agent: %q", gotUA)
	}
	for _, ck := range []string{"buvid3=BUVID3_TEST", "SESSDATA=SESS_APP_1", "DedeUserID=9988"} {
		if !strings.Contains(gotCookie, ck) {
			t.Fatalf("Cookie %q missing %q", gotCookie, ck)
		}
	}

	// Verify exact alphabetical parameter sorting and MD5 sign.
	baseQuery, signPart, ok := strings.Cut(gotQuery, "&sign=")
	if !ok || len(signPart) != 32 {
		t.Fatalf("missing or invalid sign in query %q", gotQuery)
	}
	sum := md5.Sum([]byte(baseQuery + appFeedSec))
	if wantSign := hex.EncodeToString(sum[:]); signPart != wantSign {
		t.Fatalf("sign = %q, want %q (base=%q)", signPart, wantSign, baseQuery)
	}
	for _, wantParam := range []string{
		"appkey=1d8b6e7d45233436",
		"build=8000300",
		"column=1",
		"fnval=464",
		"mobi_app=android",
		"platform=android",
		"pull=true",
		"ts=1735689600",
	} {
		if !strings.Contains(baseQuery, wantParam) {
			t.Fatalf("query %q missing %q", baseQuery, wantParam)
		}
	}

	if len(videos) != 2 {
		t.Fatalf("len(videos) = %d, want 2", len(videos))
	}
	v0 := videos[0]
	if v0.BVID != "BV1GJ411x7h7" || v0.AID != 80433022 || v0.CID != 137649199 {
		t.Fatalf("v0 IDs = (%q, %d, %d)", v0.BVID, v0.AID, v0.CID)
	}
	if v0.Duration != 213*time.Second || v0.Owner.MID != 546195 || v0.Owner.Name != "老番茄" {
		t.Fatalf("v0 meta = dur:%v owner:%+v", v0.Duration, v0.Owner)
	}
	if v0.TID != 17 || v0.TName != "单机游戏" || v0.RcmdReason != "超5万人点赞" {
		t.Fatalf("v0 tag/reason = (%d, %q, %q)", v0.TID, v0.TName, v0.RcmdReason)
	}
	if v0.Stat.View != 109000 || v0.Stat.Danmaku != 11400 {
		t.Fatalf("v0 stats = (%d, %d), want (109000, 11400)", v0.Stat.View, v0.Stat.Danmaku)
	}
	if len(v0.DislikeReasons) != 3 || v0.DislikeReasons[1].Name != "频道:单机游戏" {
		t.Fatalf("v0 DislikeReasons = %+v", v0.DislikeReasons)
	}

	v1 := videos[1]
	if v1.BVID != "BV1custom0001" || v1.Duration != (4*60+15)*time.Second || v1.Owner.Name != "测试UP" || v1.Stat.View != 8523 || v1.Stat.Danmaku != 0 {
		t.Fatalf("v1 = %+v", v1)
	}
}

func TestSetAuthorBlockedAndUnblocked(t *testing.T) {
	t.Parallel()
	var acts []string
	var fids []string
	var csrfs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/relation/modify":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			acts = append(acts, r.Form.Get("act"))
			fids = append(fids, r.Form.Get("fid"))
			csrfs = append(csrfs, r.Form.Get("csrf"))
			_, _ = w.Write([]byte(`{"code":0,"message":"0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err == nil {
		t.Fatalf("expected error when signed out")
	}

	c.SetSession(Session{SESSDATA: "SESS", BiliJCT: "CSRF_TOK", DedeUserID: "1"})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err != nil {
		t.Fatalf("block failed: %v", err)
	}
	if err := c.SetAuthorBlocked(context.Background(), 12345, false); err != nil {
		t.Fatalf("unblock failed: %v", err)
	}
	if len(acts) != 2 || acts[0] != "5" || acts[1] != "6" || fids[0] != "12345" || csrfs[0] != "CSRF_TOK" {
		t.Fatalf("unexpected relation/modify calls: acts=%v fids=%v csrfs=%v", acts, fids, csrfs)
	}
}

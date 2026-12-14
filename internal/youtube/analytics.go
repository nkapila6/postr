package youtube

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ChannelStats are a channel's lifetime totals from the Data API.
type ChannelStats struct {
	Subscribers, Views, Videos int64
}

func (c *Client) ChannelStats(ctx context.Context) (ChannelStats, error) {
	var r struct {
		Items []struct {
			Statistics struct {
				Subs   string `json:"subscriberCount"`
				Views  string `json:"viewCount"`
				Videos string `json:"videoCount"`
			} `json:"statistics"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, apiBase+"/channels?part=statistics&mine=true", nil, &r); err != nil {
		return ChannelStats{}, err
	}
	if len(r.Items) == 0 {
		return ChannelStats{}, errors.New("no channel")
	}
	n := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
	st := r.Items[0].Statistics
	return ChannelStats{n(st.Subs), n(st.Views), n(st.Videos)}, nil
}

// Day is one day of YouTube Analytics for a channel.
type Day struct {
	Date                        time.Time
	Views, Minutes, AvgSeconds  int64
	Likes, SubsGained, SubsLost int64
}

// ErrNoAnalytics means the login predates the analytics permission (or the
// API isn't switched on in the Google Cloud project).
var ErrNoAnalytics = errors.New("watch time needs a fresh YouTube login with the analytics permission")

// Analytics returns daily numbers for the last `days` days. YouTube's
// numbers lag about two days behind.
func (c *Client) Analytics(ctx context.Context, days int) ([]Day, error) {
	end := time.Now().UTC()
	q := url.Values{
		"ids":        {"channel==MINE"},
		"startDate":  {end.AddDate(0, 0, -days).Format("2006-01-02")},
		"endDate":    {end.Format("2006-01-02")},
		"metrics":    {"views,estimatedMinutesWatched,averageViewDuration,likes,subscribersGained,subscribersLost"},
		"dimensions": {"day"},
		"sort":       {"day"},
	}
	rows, err := c.report(ctx, q)
	if err != nil {
		return nil, err
	}
	num := func(v any) int64 {
		if f, ok := v.(float64); ok {
			return int64(f)
		}
		return 0
	}
	var out []Day
	for _, row := range rows {
		if len(row) < 7 {
			continue
		}
		d, _ := time.Parse("2006-01-02", row[0].(string))
		out = append(out, Day{d, num(row[1]), num(row[2]), num(row[3]), num(row[4]), num(row[5]), num(row[6])})
	}
	return out, nil
}

func (c *Client) report(ctx context.Context, q url.Values) ([][]any, error) {
	var r struct {
		Rows [][]any `json:"rows"`
	}
	err := c.call(ctx, http.MethodGet, "https://youtubeanalytics.googleapis.com/v2/reports?"+q.Encode(), nil, &r)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
		return nil, ErrNoAnalytics
	}
	return r.Rows, err
}

func f64(v any) float64 {
	f, _ := v.(float64)
	return f
}

// Share is one slice of a breakdown: a traffic source or a country.
type Share struct {
	Key   string
	Views int64
}

// breakdown is views over the last `days` days split by one dimension.
func (c *Client) breakdown(ctx context.Context, dim string, days int) ([]Share, error) {
	end := time.Now().UTC()
	rows, err := c.report(ctx, url.Values{
		"ids":        {"channel==MINE"},
		"startDate":  {end.AddDate(0, 0, -days).Format("2006-01-02")},
		"endDate":    {end.Format("2006-01-02")},
		"metrics":    {"views"},
		"dimensions": {dim},
		"sort":       {"-views"},
	})
	if err != nil {
		return nil, err
	}
	var out []Share
	for _, r := range rows {
		if len(r) >= 2 {
			k, _ := r[0].(string)
			out = append(out, Share{k, int64(f64(r[1]))})
		}
	}
	return out, nil
}

// TrafficSources says where views came from: SHORTS, YT_SEARCH, RELATED_VIDEO...
func (c *Client) TrafficSources(ctx context.Context, days int) ([]Share, error) {
	return c.breakdown(ctx, "insightTrafficSourceType", days)
}

// Countries is views by ISO 3166-1 alpha-2 country code.
func (c *Client) Countries(ctx context.Context, days int) ([]Share, error) {
	return c.breakdown(ctx, "country", days)
}

// RetentionPoint is how many viewers were still watching at a point in a
// video. Watch is the share of views still watching (above 1 means rewatches,
// common on Shorts). Relative compares that to similar videos, 0.5 is average.
type RetentionPoint struct {
	At, Watch, Relative float64
}

// Retention is a video's audience retention curve, in 100 steps.
func (c *Client) Retention(ctx context.Context, videoID, published string) ([]RetentionPoint, error) {
	start := "2005-02-14"
	if t, err := time.Parse(time.RFC3339, published); err == nil {
		start = t.UTC().Format("2006-01-02")
	}
	rows, err := c.report(ctx, url.Values{
		"ids":        {"channel==MINE"},
		"startDate":  {start},
		"endDate":    {time.Now().UTC().Format("2006-01-02")},
		"metrics":    {"audienceWatchRatio,relativeRetentionPerformance"},
		"dimensions": {"elapsedVideoTimeRatio"},
		"filters":    {"video==" + videoID},
	})
	if err != nil {
		return nil, err
	}
	var out []RetentionPoint
	for _, r := range rows {
		if len(r) >= 3 {
			out = append(out, RetentionPoint{f64(r[0]), f64(r[1]), f64(r[2])})
		}
	}
	return out, nil
}

// SubsByVideo is subscribers gained on each video's watch page, all time,
// by video id. Only videos that gained or lost any are listed.
func (c *Client) SubsByVideo(ctx context.Context) (map[string]int64, error) {
	rows, err := c.report(ctx, url.Values{
		"ids":        {"channel==MINE"},
		"startDate":  {"2005-02-14"},
		"endDate":    {time.Now().UTC().Format("2006-01-02")},
		"metrics":    {"subscribersGained,subscribersLost"},
		"dimensions": {"video"},
		"sort":       {"-subscribersGained"},
		"maxResults": {"200"},
	})
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, r := range rows {
		if len(r) >= 3 {
			id, _ := r[0].(string)
			if n := int64(f64(r[1]) - f64(r[2])); n != 0 || f64(r[1]) > 0 {
				out[id] = n
			}
		}
	}
	return out, nil
}

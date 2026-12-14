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
	var r struct {
		Rows [][]any `json:"rows"`
	}
	err := c.call(ctx, http.MethodGet, "https://youtubeanalytics.googleapis.com/v2/reports?"+q.Encode(), nil, &r)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
		return nil, ErrNoAnalytics
	}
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
	for _, row := range r.Rows {
		if len(row) < 7 {
			continue
		}
		d, _ := time.Parse("2006-01-02", row[0].(string))
		out = append(out, Day{d, num(row[1]), num(row[2]), num(row[3]), num(row[4]), num(row[5]), num(row[6])})
	}
	return out, nil
}

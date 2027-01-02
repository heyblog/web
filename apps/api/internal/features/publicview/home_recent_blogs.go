package publicview

import (
	"context"
	"time"
)

const homeRecentBlogsLimit = 10

type HomeRecentBlogs struct {
	RecentBlogs []RecentBlog `json:"recentBlogs" maxItems:"10" nullable:"false"`
}

type RecentBlog struct {
	ShortID    string    `json:"shortId"`
	Name       string    `json:"name"`
	Host       string    `json:"host"`
	ApprovedAt time.Time `json:"approvedAt"`
}

func (service *Service) HomeRecentBlogs(ctx context.Context) (HomeRecentBlogs, error) {
	rows, err := service.recentBlogs.ListHomeRecentBlogs(ctx, homeRecentBlogsLimit)
	if err != nil {
		return HomeRecentBlogs{}, internalError(err, "list recent blogs")
	}
	view := HomeRecentBlogs{RecentBlogs: make([]RecentBlog, 0, len(rows))}
	for _, row := range rows {
		if !row.ReviewedAt.Valid {
			return HomeRecentBlogs{}, internalError(invalidSiteTimestamp("approval"), "map recent blogs")
		}
		view.RecentBlogs = append(view.RecentBlogs, RecentBlog{ShortID: row.ShortID, Name: row.Name, Host: row.NormalizedHost, ApprovedAt: row.ReviewedAt.Time})
	}
	return view, nil
}

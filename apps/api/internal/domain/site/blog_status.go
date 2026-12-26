package site

type BlogStatus string

const (
	BlogUnreviewed BlogStatus = "UNREVIEWED"
	BlogConfirmed  BlogStatus = "BLOG"
	BlogHybrid     BlogStatus = "HYBRID"
	BlogExcluded   BlogStatus = "NON_BLOG"
	BlogURLInvalid BlogStatus = "URL_INVALID"
)

func (status BlogStatus) IsValid() bool {
	switch status {
	case BlogUnreviewed, BlogConfirmed, BlogHybrid, BlogExcluded, BlogURLInvalid:
		return true
	default:
		return false
	}
}

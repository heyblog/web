-- +goose Up
ALTER TABLE content.announcements DROP CONSTRAINT announcements_banner_window_exclude;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT FROM content.announcements a
        JOIN content.announcements b ON a.id < b.id
        WHERE a.kind = 'BANNER' AND a.status = 'PUBLISHED'
          AND b.kind = 'BANNER' AND b.status = 'PUBLISHED'
          AND tstzrange(a.starts_at, a.ends_at, '[)') && tstzrange(b.starts_at, b.ends_at, '[)')
    ) THEN
        RAISE EXCEPTION 'Archive overlapping published banners before reverting the banner carousel';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE content.announcements ADD CONSTRAINT announcements_banner_window_exclude
    EXCLUDE USING gist (tstzrange(starts_at, ends_at, '[)') WITH &&)
    WHERE (kind = 'BANNER' AND status = 'PUBLISHED');

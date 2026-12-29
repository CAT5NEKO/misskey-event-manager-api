CREATE TABLE IF NOT EXISTS instance_branding (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    logo_png BYTEA NOT NULL,
    og_image_jpeg BYTEA NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

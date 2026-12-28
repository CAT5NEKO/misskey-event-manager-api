ALTER TABLE users DROP CONSTRAINT IF EXISTS users_bio_check;
ALTER TABLE users ADD CONSTRAINT users_bio_check CHECK (char_length(bio) <= 1500);

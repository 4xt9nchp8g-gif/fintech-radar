-- +goose Up
ALTER TABLE users
ADD COLUMN home_latitude DOUBLE PRECISION
CHECK (home_latitude BETWEEN -90 AND 90);

ALTER TABLE users
ADD COLUMN home_longitude DOUBLE PRECISION
CHECK (home_longitude BETWEEN -180 AND 180);

ALTER TABLE users
ADD CONSTRAINT chk_home_location CHECK (
    (home_latitude IS NULL AND home_longitude IS NULL)
    OR
    (home_latitude IS NOT NULL AND home_longitude IS NOT NULL)
);
-- +goose Down
ALTER TABLE users
DROP CONSTRAINT chk_home_location;

ALTER TABLE users
DROP COLUMN home_latitude,
DROP COLUMN home_longitude;

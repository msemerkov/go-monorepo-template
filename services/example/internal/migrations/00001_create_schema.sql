-- +goose Up
CREATE SCHEMA example;

-- +goose Down
DROP SCHEMA example;

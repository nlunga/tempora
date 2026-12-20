-- +goose Up
-- The last TOTP time step accepted for each administrator. A login is
-- accepted only with a later step, consumed in one conditional UPDATE, so
-- an authenticator code cannot be used twice, also not after an API
-- restart (the record used to be in memory) or by parallel sign-ins.
-- NULL until the first MFA sign-in, and reset when the secret changes.
ALTER TABLE admin_users ADD COLUMN totp_last_step INTEGER CHECK (totp_last_step >= 0);

-- +goose Down
ALTER TABLE admin_users DROP COLUMN totp_last_step;

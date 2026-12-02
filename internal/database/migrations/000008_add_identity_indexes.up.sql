CREATE INDEX otp_challenges_phone_created_idx ON otp_challenges(phone_e164, created_at DESC);

-- Add a column for storing the target controller password used to
-- authenticate during model migration. This replaces the previously stored
-- target macaroons, which are no longer used for migration authentication.
ALTER TABLE model_migration_export_target_auth ADD COLUMN target_password TEXT;
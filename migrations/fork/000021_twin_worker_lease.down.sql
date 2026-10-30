-- 000021 down: remove worker lease and run-origin fields.
DROP INDEX IF EXISTS idx_twin_schedule_lease;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS locked_until;
ALTER TABLE twin_scene_schedules DROP COLUMN IF EXISTS locked_by;
ALTER TABLE twin_generation_runs DROP COLUMN IF EXISTS origin;
ALTER TABLE twin_generation_runs DROP COLUMN IF EXISTS created_is_admin;
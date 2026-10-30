-- 000018 down: drop lifecycle tables and the scene pointer.
-- Legacy twin_scenes columns from 000017 are intentionally left alone: they
-- still hold data written by the first-cut product, and dropping them would be
-- destructive.
DROP TABLE IF EXISTS twin_scene_schedules;
DROP TABLE IF EXISTS twin_scene_permissions;
DROP TABLE IF EXISTS twin_scene_reviews;
DROP TABLE IF EXISTS twin_generation_runs;
DROP TABLE IF EXISTS twin_scene_versions;
ALTER TABLE twin_scenes DROP COLUMN IF EXISTS current_version_id;
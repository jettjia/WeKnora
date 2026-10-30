-- 000018 down（sqlite）：只删生命周期表与新增列，保留 000017 的旧数据列。
DROP TABLE IF EXISTS twin_scene_schedules;
DROP TABLE IF EXISTS twin_scene_permissions;
DROP TABLE IF EXISTS twin_scene_reviews;
DROP TABLE IF EXISTS twin_generation_runs;
DROP TABLE IF EXISTS twin_scene_versions;
ALTER TABLE twin_scenes DROP COLUMN current_version_id;
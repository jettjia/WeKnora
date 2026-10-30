-- 000019 down: remove scene visibility and ACL display name.
ALTER TABLE twin_scene_permissions DROP COLUMN IF EXISTS subject_name;
ALTER TABLE twin_scenes DROP COLUMN IF EXISTS visibility;
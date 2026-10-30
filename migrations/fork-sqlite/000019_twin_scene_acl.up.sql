-- 000019: scene visibility + ACL display name (sqlite).
ALTER TABLE twin_scenes ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'domain_grant';
ALTER TABLE twin_scene_permissions ADD COLUMN subject_name VARCHAR(128) NOT NULL DEFAULT '';
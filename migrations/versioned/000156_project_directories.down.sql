DROP TABLE project_directory_jobs;
DROP TABLE project_work_directories;
ALTER TABLE local_project_bindings DROP COLUMN directory_name;
ALTER TABLE projects DROP COLUMN primary_directory_id;

-- 只保存输入区偏好；旧会话的空目标表示普通对话，不影响任务鉴权。
ALTER TABLE sessions ADD COLUMN execution_target VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN execution_device_id VARCHAR(36) NOT NULL DEFAULT '';

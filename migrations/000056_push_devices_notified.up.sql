-- 000056: push_devices.notified = this device was sent a new-mail push since
-- its notifications were last cleared. A data-only app shows the
-- notifications itself, so when the user looks at their mail on another
-- client the server has to tell it to remove them (push.clear); the flag
-- keeps that to the devices that actually have something to remove.

ALTER TABLE push_devices ADD COLUMN notified boolean NOT NULL DEFAULT false;

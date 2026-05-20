-- Drop the room type distinction (conference vs permanent).
--
-- The type carried no behaviour: every room is created in LiveKit, joined and
-- recorded identically. It was only a label. The scheduled_at timestamp stays
-- as plain, optional metadata.
ALTER TABLE rooms DROP COLUMN type;

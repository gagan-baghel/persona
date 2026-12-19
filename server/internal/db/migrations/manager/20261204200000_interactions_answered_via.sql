-- Who answered a card (#22663), next to ended_by and written once the manager accepts the answer, never from what a
-- client says: the device that answered on the apps' POST /api/v1/interactions/{id}/resolve (its id and name as the hub
-- authenticated them, the platform the app declares, its role, and whether it is one of the owner's own), an extension,
-- the hub token or a pairing code (no device), or a chat channel (lark, telegram). JSON of db.CardAnswerer; NULL when no
-- one answered (expired, withdrawn, cleared), when it was answered for the owner (assistant, remembered, authorization;
-- ended_by says which), or for a card answered before this column.
ALTER TABLE interactions ADD COLUMN IF NOT EXISTS answered_via jsonb;

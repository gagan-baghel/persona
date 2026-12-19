-- storage.NewState and storage.State in server/internal/extmgr/storage/types.go define the outer JSON object.
-- storageCall and storageStart in server/internal/extmgr/extension_storage.go marshal NewState for initialization.
-- storageCallUpdate, storageStart and the owner restore callback use loadBusinessStorage to validate the stored
-- object before returning it or marshaling State. Arbitrary extension payloads are nested inside the object.
-- ExtensionStorage and RestoreExtensionStorage in server/internal/db/extension_storage.go persist those bytes.
-- DeleteExtensionRecordRetainingData leaves state intact when retaining a space.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE extension_storage_spaces
    DROP CONSTRAINT IF EXISTS extension_storage_spaces_state_shape,
    ADD CONSTRAINT extension_storage_spaces_state_shape
        CHECK (jsonb_typeof(state) = 'object') NOT VALID;

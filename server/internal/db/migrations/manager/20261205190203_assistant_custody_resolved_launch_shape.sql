-- assistant_custody.resolved_launch holds the JSON of assistantwire.ResolvedLaunchWire (#23406): the launch path
-- (Service.recordCustodyResolvedLaunch) marshals that struct, so the value is an object, or SQL NULL when the record
-- names no launch, and DB.PutCustody refuses anything else. The shape check keeps it so.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE assistant_custody
    DROP CONSTRAINT IF EXISTS assistant_custody_resolved_launch_shape,
    ADD CONSTRAINT assistant_custody_resolved_launch_shape
        CHECK (jsonb_typeof(resolved_launch) = 'object') NOT VALID;

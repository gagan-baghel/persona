ALTER TABLE extension_conversation_bindings
    ADD COLUMN installation_revoked boolean NOT NULL DEFAULT false;

UPDATE extension_conversation_bindings AS binding
SET installation_revoked = true
FROM plugins AS plugin
WHERE binding.status = 'invalidated'
    AND binding.installation_scope = plugin.id || '@' || (extract(epoch FROM plugin.installed_at) * 1000000)::bigint
    AND (NOT plugin.enabled OR EXISTS (
        SELECT 1 FROM plugin_audit
        WHERE plugin_audit.plugin = binding.extension_id AND action = 'disabled' AND at >= binding.updated_at
    ));

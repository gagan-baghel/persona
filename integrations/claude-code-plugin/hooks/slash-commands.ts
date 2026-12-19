// Keep these lists and command syntax in sync with node/ccplugin_slash.go; TestCCPluginSlashPolicyParity checks them.
export const safeSlashBuiltins = 'compact clear model effort'
export const blockedSlashBuiltins = 'exit quit logout login config permissions allowed-tools terminal-setup vim doctor bug mcp plugin marketplace install uninstall upgrade resume rewind fork export status cost context help init memory add-dir ide hooks agents sandbox voice fast rate-limit-options release-notes privacy-settings security-review statusline theme usage plan output-style keybindings tasks todos rename copy debug feedback insights remote-control rc reload-plugins desktop mobile teleport branch btw'

/** Native owner input may run these built-ins or a custom skill matching the node's command-name syntax. */
export function safeSlashCommand(text: string): boolean {
  const trimmed = text.trim()
  if (/[\r\n\0]/.test(trimmed)) return false
  const word = trimmed.split(/\s+/, 1)[0] ?? ''
  if (!/^\/[a-z][a-z0-9_:-]*$/i.test(word)) return false
  const name = word.slice(1).toLowerCase()
  return safeSlashBuiltins.split(' ').includes(name) || !blockedSlashBuiltins.split(' ').includes(name)
}

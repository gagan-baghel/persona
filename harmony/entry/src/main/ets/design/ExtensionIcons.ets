/** Extension icon names never become resource paths supplied by an extension. */
export function extensionIcon(name: string): Resource {
  if (name === 'list') return $r('sys.symbol.list_bullet');
  if (name === 'bell') return $r('sys.symbol.bell');
  if (name === 'calendar') return $r('sys.symbol.calendar');
  if (name === 'doc') return $r('sys.symbol.doc_plaintext');
  if (name === 'gauge' || name === 'chart') return $r('sys.symbol.gauge_with_dots_needle_33percent');
  if (name === 'check') return $r('sys.symbol.checkmark');
  if (name === 'clock') return $r('sys.symbol.clock');
  if (name === 'warning') return $r('sys.symbol.exclamationmark_triangle');
  if (name === 'person') return $r('sys.symbol.person');
  if (name === 'link') return $r('sys.symbol.link');
  if (name === 'folder') return $r('sys.symbol.folder');
  if (name === 'settings') return $r('sys.symbol.gearshape');
  if (name === 'play') return $r('sys.symbol.play_fill');
  if (name === 'merge') return $r('sys.symbol.arrow_triangle_merge');
  return $r('sys.symbol.square_grid_2x2');
}

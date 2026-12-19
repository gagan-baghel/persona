// CommentBar owns the selection toolbar and supplies every row from its projection and the comment field.
// SelectionMenu only renders those rows (SelectionMenu.test.tsx, #31799).
import { Menu } from "../../../ui/atoms";
import type { IconName } from "../../../ui/icons";
import type { SelectionMenuEntryID } from "../../chat/selection-toolbar-placements";

export interface SelectionMenuRow {
  id: SelectionMenuEntryID;
  label: string;
  icon: IconName;
  /** A shortcut that does the same outside the menu, at the row's end. */
  hint?: string;
  /** The letter that chooses the row while the menu is open. */
  accel?: string;
  divider: boolean;
  onSelect: () => void;
}

/** Opens at the pointer (or under the selection's end, from the keyboard); `header` is the selected words, as written. */
export function SelectionMenu({ point, header, rows, onClose }: {
  point: { x: number; y: number };
  header: string;
  rows: readonly SelectionMenuRow[];
  onClose: () => void;
}) {
  return (
    <Menu
      anchor={null}
      point={point}
      header={header}
      headerAsWritten
      onClose={onClose}
      width={200}
      items={rows.map((row) => ({ key: row.id, label: row.label, icon: row.icon, hint: row.hint, accel: row.accel, divider: row.divider, onSelect: row.onSelect }))}
    />
  );
}

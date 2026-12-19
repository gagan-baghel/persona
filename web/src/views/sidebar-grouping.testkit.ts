// Tests' way to the Agents list's grouping (#22669): a section of the title row's ⋯ (agentListItems), no button of its
// own. The ⋯ also holds the order and the row style as radios; the grouping's are the ones named after a grouping.
// Test-only: imported by Sidebar*.test.tsx and HighlightsList.test.tsx.
import { act } from "react";
import { t } from "../i18n";

/** The groupings' names as the menu draws them, in the language the test runs in now. */
const groupingNames = () => new Set([
  ...["by_highlights", "by_todo", "by_machine", "by_repo", "by_project", "by_state", "by_code_projects"].map((k) => t(`lib-agent-groups.${k}`)),
  t("work-entry.pending"),
]);

/** The Agents title row's ⋯ (data-testid agents-list-menu) inside `root`. */
export const listMenuButton = (root: ParentNode = document) => root.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]');

/** The open ⋯'s grouping radios, in its order. */
export const groupingRadios = () => {
  const names = groupingNames();
  return [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')].filter((b) => names.has(b.textContent?.trim() ?? ""));
};

/** The open ⋯'s order radios (Smart priority, Priority, Recently updated, Fixed order), picked by their own names: the grouping's
 *  come before them since #22669. */
export const sortRadios = () => {
  const names = new Set(["sort_smart", "sort_priority", "sort_updated", "sort_structural"].map((k) => t(`sidebar.${k}`)));
  return [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')].filter((b) => names.has(b.textContent?.trim() ?? ""));
};

/** Opens the ⋯ and returns its grouping radios (none while the hub offers one grouping only). */
export async function openGroupingMenu(root: ParentNode = document): Promise<HTMLButtonElement[]> {
  await act(async () => listMenuButton(root)!.click());
  return groupingRadios();
}

/** Closes the ⋯ again (a second press on it). */
export async function closeListMenu(root: ParentNode = document): Promise<void> {
  if (document.querySelector('[role="menu"]')) await act(async () => listMenuButton(root)!.click());
}

/** The groupings the ⋯ offers and the one it checks, the menu closed again. */
export async function offeredGroupings(root: ParentNode = document): Promise<{ labels: string[]; checked: string | undefined }> {
  const items = await openGroupingMenu(root);
  const shown = { labels: items.map((b) => b.textContent?.trim() ?? ""), checked: items.find((b) => b.getAttribute("aria-checked") === "true")?.textContent?.trim() };
  await closeListMenu(root);
  return shown;
}

/** The grouping the ⋯ checks (what the title row's button used to name), the menu closed again. */
export const checkedGrouping = async (root: ParentNode = document) => (await offeredGroupings(root)).checked;

/** Chooses the grouping named `label` from the ⋯. */
export async function chooseGroupingFromMenu(label: string, root: ParentNode = document): Promise<void> {
  const items = await openGroupingMenu(root);
  const item = items.find((b) => b.textContent?.trim() === label);
  if (!item) throw new Error(`no grouping "${label}" in the ⋯ (offered: ${items.map((b) => b.textContent).join(", ")})`);
  await act(async () => item.click());
}

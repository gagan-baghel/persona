//! One chat's items and how far they are known to be complete (`spec/fixtures/continuity/README.md`).
//!
//! The reference is iOS's `ChatStore`, not another client's older port. Repeated full items replace stale copies,
//! opened work stays expanded across repeated pages, and authoritative supervision evidence is retained monotonically.

use std::collections::HashSet;
use std::sync::Arc;

use crate::item::Item;

/// What a batch means for the chat's continuity.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Gap {
    /// Nothing to fetch.
    None,
    /// Lines are missing after `covered`: fetch them immediately.
    Fill,
    /// The chat cannot be stitched together: fetch the latest page instead.
    Reload,
}

/// The fields of one batch of items, as a response or a push carries them.
#[derive(Debug, Default)]
pub struct Batch {
    pub items: Vec<Item>,
    pub history: Option<String>,
    pub from_seq: Option<i64>,
    pub to_seq: Option<i64>,
    pub committed_to_seq: Option<i64>,
    pub backlog: bool,
    pub has_more: Option<bool>,
    pub more_after: bool,
}

#[derive(Debug, Default)]
pub struct Reducer {
    items: Vec<Arc<Item>>,
    ids: HashSet<String>,
    history: Option<String>,
    /// Target history token while a non-destructive lightweight tip-reset reload is in flight.
    reloading_history: Option<String>,
    covered: i64,
    /// Stable persisted watermark when a live synthetic projection inflated `covered` (`to_seq`) past durable history.
    /// Always strictly less than `covered` when present; `None` means `covered` itself is committed.
    committed_to_seq: Option<i64>,
    /// End of the last capped page of an incremental re-read that started at or below `committed_to_seq`: the next
    /// page continuing from it still re-reads the uncommitted tail.
    reread_through: Option<i64>,
    has_more: Option<bool>,
    loaded_once: bool,
    /// Work opened by the user, retained when a repeated page still carries its fold.
    opened: std::collections::HashMap<String, Arc<Item>>,
}

impl Reducer {
    pub fn new() -> Self {
        Self::default()
    }

    pub fn items(&self) -> &[Arc<Item>] {
        &self.items
    }
    pub fn history(&self) -> Option<&str> {
        self.history.as_deref()
    }
    pub fn covered(&self) -> i64 {
        self.covered
    }
    pub fn committed_to_seq(&self) -> Option<i64> {
        self.committed_to_seq
    }
    /// Cursor safe for incremental catch-up (`after_seq`) and reconnect (`since_seq`):
    /// anchored at `committed_to_seq` while a live synthetic projection exceeds durable history.
    pub fn stable_covered(&self) -> i64 {
        self.committed_to_seq.map_or(self.covered, |c| c.min(self.covered))
    }
    pub fn has_more(&self) -> Option<bool> {
        self.has_more
    }
    pub fn loaded_once(&self) -> bool {
        self.loaded_once
    }
    pub fn is_reloading_history(&self) -> bool {
        self.reloading_history.is_some()
    }
    /// Clears an in-flight lightweight tip-reset reload marker when the reload fails or is cancelled.
    pub fn clear_pending_reload(&mut self) {
        self.reloading_history = None;
    }
    pub fn first_seq(&self) -> Option<i64> {
        self.items.first().map(|i| i.seq)
    }
    fn last_seq(&self) -> Option<i64> {
        self.items.last().map(|i| i.seq)
    }

    /// Restores cached state without treating the cache as a received backlog.
    pub fn restore(
        &mut self,
        items: Vec<Item>,
        history: Option<String>,
        covered: i64,
        has_more: Option<bool>,
        loaded_once: bool,
    ) {
        self.clear();
        self.opened.clear();
        self.reloading_history = None;
        self.items = items.into_iter().map(Arc::new).collect();
        self.history = history;
        self.covered = covered.max(0);
        self.committed_to_seq = None;
        self.reread_through = None;
        self.has_more = has_more;
        self.loaded_once = loaded_once;
    }

    fn update_committed(&mut self, committed_to_seq: Option<i64>, authoritative_tail: bool) {
        match committed_to_seq {
            Some(c) if c >= 0 && c < self.covered => self.committed_to_seq = Some(c),
            Some(_) => self.committed_to_seq = None,
            None if authoritative_tail => self.committed_to_seq = None,
            None => {
                if self.committed_to_seq.is_some_and(|c| c >= self.covered) {
                    self.committed_to_seq = None;
                }
            }
        }
        if self.committed_to_seq.is_none() {
            self.reread_through = None;
        }
    }

    /// Applies an authoritative HTTP latest page (`GET /items`): omitting `committed_to_seq` clears any prior synthetic watermark.
    pub fn apply_latest(&mut self, batch: Batch) -> Gap {
        self.apply_inner(batch, true)
    }

    /// Applies a page or a push and says whether lines must be fetched.
    pub fn apply(&mut self, batch: Batch) -> Gap {
        self.apply_inner(batch, false)
    }

    fn apply_inner(&mut self, batch: Batch, authoritative_tail: bool) -> Gap {
        let Batch {
            items,
            history,
            from_seq,
            to_seq,
            committed_to_seq,
            backlog,
            has_more,
            more_after,
        } = batch;
        if let Some(pending) = self.reloading_history.clone() {
            if let Some(h) = &history
                && h != &pending
            {
                self.reloading_history = None;
            } else if history.as_deref() == Some(pending.as_str())
                && from_seq.is_none()
                && !more_after
                && (has_more.is_some() || backlog)
            {
                self.reloading_history = None;
                self.replace_with_committed(items, history, to_seq, committed_to_seq, has_more.unwrap_or(true));
                if backlog {
                    self.loaded_once = true;
                }
                return Gap::None;
            } else {
                // Keep the previous visible page intact while GET /items is in flight.
                return Gap::None;
            }
        }
        if let (Some(new), Some(old)) = (&history, &self.history)
            && new != old
        {
            if items.is_empty() && from_seq.is_some_and(|f| f > 0) {
                self.reloading_history = Some(new.clone());
                return Gap::Reload;
            }
            self.restore(Vec::new(), Some(new.clone()), 0, None, false);
            if from_seq.is_some_and(|f| f > 0) {
                return Gap::Reload;
            }
        }
        if history.is_some() {
            self.history = history.clone();
        }
        let Some(to_seq) = to_seq else {
            self.merge(items, backlog, has_more);
            self.covered = self.covered.max(self.last_seq().unwrap_or(0));
            self.update_committed(committed_to_seq, authoritative_tail);
            return if more_after { Gap::Reload } else { Gap::None };
        };
        if let Some(from_seq) = from_seq {
            // An incremental read anchored at or before an uncommitted synthetic watermark whose complete answer
            // ends below the inflated `covered` means the live tail shrank on persistence: reload cleanly to drop
            // obsolete synthetic steps and refresh `committed_to_seq`.
            if self.committed_to_seq.is_some_and(|c| from_seq <= c) && !more_after && to_seq < self.covered {
                return Gap::Reload;
            }
            // A read that starts at or below the uncommitted watermark (or continues such a read page by page) is the
            // complete answer for `(from_seq, to_seq]`. Synthetic items in that range that it no longer carries were
            // replaced on persistence, often by the same line under a new id: drop them before merging by id, or the
            // old projection stays beside the persisted copy.
            let reread = self
                .committed_to_seq
                .filter(|&c| from_seq <= c || self.reread_through == Some(from_seq))
                .filter(|_| !items.is_empty());
            if let Some(committed) = reread {
                self.drop_uncommitted_tail(committed.max(from_seq), Some(to_seq));
            }
            self.merge(items, backlog, has_more);
            if self.covered == 0 && from_seq > 0 {
                return if self.loaded_once { Gap::Reload } else { Gap::None };
            }
            if from_seq > self.covered {
                return Gap::Fill;
            }
            self.covered = self.covered.max(to_seq);
            if reread.is_some() {
                self.reread_through = more_after.then_some(to_seq);
            }
            // A complete re-read reaching the tip settles the watermark: what it says about `committed_to_seq`
            // (including saying nothing, which means the tail is persisted) replaces the old one.
            let settles = reread.is_some() && !more_after && to_seq >= self.covered;
            self.update_committed(committed_to_seq, authoritative_tail || settles);
            return if more_after { Gap::Fill } else { Gap::None };
        }
        if self.covered > 0 && items.first().is_some_and(|first| first.seq > self.covered + 1) {
            self.replace_with_committed(items, history, Some(to_seq), committed_to_seq, has_more.unwrap_or(true));
            if backlog {
                self.loaded_once = true;
            }
            return Gap::None;
        }
        // If an authoritative latest page arrives after an uncommitted synthetic projection, drop the obsolete
        // synthetic tail above the prior committed watermark before merging (or replace when the page no longer
        // overlaps the committed prefix).
        if authoritative_tail && let Some(prev_committed) = self.committed_to_seq {
            let disjoint = to_seq < prev_committed || items.first().is_some_and(|first| first.seq > prev_committed + 1);
            if disjoint {
                self.replace_with_committed(items, history, Some(to_seq), committed_to_seq, has_more.unwrap_or(true));
                if backlog {
                    self.loaded_once = true;
                }
                return Gap::None;
            }
            let shrank = to_seq < self.covered;
            if !items.is_empty() || to_seq <= prev_committed {
                self.drop_uncommitted_tail(prev_committed, (!shrank).then_some(to_seq));
            }
            self.merge(items, backlog, has_more);
            self.covered = if shrank { to_seq } else { self.covered.max(to_seq) };
            self.update_committed(committed_to_seq, true);
            return Gap::None;
        }
        self.merge(items, backlog, has_more);
        self.covered = self.covered.max(to_seq);
        self.update_committed(committed_to_seq, authoritative_tail);
        Gap::None
    }

    /// A reload's latest page keeps strictly newer pushes of the same history, without claiming coverage through them.
    pub fn replace(&mut self, items: Vec<Item>, history: Option<String>, to_seq: Option<i64>, has_more: bool) {
        self.replace_with_committed(items, history, to_seq, None, has_more);
    }

    /// Same as [`Reducer::replace`], also recording the page's authoritative `committed_to_seq` watermark.
    pub fn replace_with_committed(
        &mut self,
        items: Vec<Item>,
        history: Option<String>,
        to_seq: Option<i64>,
        committed_to_seq: Option<i64>,
        has_more: bool,
    ) {
        let same_history = history.is_none() || history == self.history;
        let synthetic_shrank = self.committed_to_seq.is_some() && to_seq.is_some_and(|to| to < self.covered);
        let keep: Vec<Arc<Item>> = match to_seq {
            Some(to) if same_history && !synthetic_shrank => {
                self.items.iter().filter(|i| i.seq > to).cloned().collect()
            }
            _ => Vec::new(),
        };
        self.items.clear();
        self.ids.clear();
        self.opened.clear();
        self.reloading_history = None;
        self.reread_through = None;
        self.has_more = Some(has_more);
        if history.is_some() {
            self.history = history;
        }
        self.merge(items, false, None);
        self.merge_shared(keep);
        self.covered = to_seq.unwrap_or_else(|| self.last_seq().unwrap_or(0));
        self.update_committed(committed_to_seq, true);
    }

    /// An older page sets pagination directly, without changing history, coverage or `loaded_once`.
    pub fn older(&mut self, items: Vec<Item>, has_more: Option<bool>) {
        if has_more.is_some() {
            self.has_more = has_more;
        }
        self.merge(items, false, None);
    }

    /// Puts an opened fold's work back in its place, all pages at once, leaving out folds in the response.
    pub fn unfold(&mut self, fold_id: &str, work: Vec<Item>) {
        let Some(index) = self.items.iter().position(|i| i.id == fold_id) else {
            return;
        };
        let retained = self.items.remove(index);
        self.ids.remove(fold_id);
        self.opened.insert(fold_id.to_owned(), retained);
        self.merge(work.into_iter().filter(|i| i.kind != "fold").collect(), false, None);
    }

    pub(crate) fn find(&self, id: &str) -> Option<&Arc<Item>> {
        self.items.iter().find(|i| i.id == id)
    }

    fn clear(&mut self) {
        self.items.clear();
        self.ids.clear();
    }

    fn drop_uncommitted_tail(&mut self, committed_floor: i64, upper_inclusive: Option<i64>) {
        self.items.retain(|item| {
            let remove = item.seq > committed_floor && upper_inclusive.is_none_or(|upper| item.seq <= upper);
            if remove {
                self.ids.remove(&item.id);
            }
            !remove
        });
        self.opened.retain(|_, fold| {
            let fold_end = fold.fold.as_ref().map_or(fold.seq, |f| f.through_seq);
            !(fold_end > committed_floor && upper_inclusive.is_none_or(|upper| fold.seq <= upper))
        });
    }

    fn newest_copies(items: Vec<Arc<Item>>) -> Vec<Arc<Item>> {
        let mut seen = HashSet::new();
        let mut newest: Vec<Arc<Item>> = Vec::with_capacity(items.len());
        for item in items.into_iter().rev() {
            if seen.insert(item.id.clone()) {
                newest.push(item);
            }
        }
        newest.reverse();
        newest
    }

    /// iOS keeps authoritative supervision evidence when a newer copy, a replacement fold or its represented work
    /// arrives. The flag is synthesized on the retained item, not treated as a new transport field.
    fn retain_promotion(
        items: Vec<Arc<Item>>,
        opened: &std::collections::HashMap<String, Arc<Item>>,
        new: &[Arc<Item>],
        deduplicated: bool,
    ) -> Vec<Arc<Item>> {
        let evidence: Vec<&Item> = items
            .iter()
            .map(Arc::as_ref)
            .chain(opened.values().map(Arc::as_ref))
            .chain(new.iter().map(Arc::as_ref))
            .filter(|item| item.has_supervision_evidence())
            .collect();
        let promoted_ids: HashSet<String> = evidence
            .iter()
            .filter(|item| item.supervision_user)
            .map(|item| item.id.clone())
            .collect();
        let promoted_folds: Vec<Item> = evidence
            .iter()
            .filter(|item| item.fold.is_some())
            .map(|item| (*item).clone())
            .collect();
        let promoted_work: Vec<Item> = evidence
            .iter()
            .filter(|item| item.is_work())
            .map(|item| (*item).clone())
            .collect();
        if evidence.is_empty() {
            return if deduplicated {
                Self::newest_copies(items)
            } else {
                items
            };
        }
        let items = if deduplicated {
            Self::newest_copies(items)
        } else {
            items
        };
        items
            .into_iter()
            .map(|item| {
                if promoted_ids.contains(&item.id)
                    || item.is_work() && promoted_folds.iter().any(|fold| fold.folds(&item))
                    || item.fold.is_some() && promoted_work.iter().any(|work| item.folds(work))
                {
                    Arc::new((*item).clone().with_supervision())
                } else {
                    item
                }
            })
            .collect()
    }

    fn merge(&mut self, new: Vec<Item>, backlog: bool, has_more: Option<bool>) {
        let new_len = new.len();
        let new_min = new.iter().map(|i| i.seq).min();
        let deduplicated = self.items.len() != self.ids.len();
        let incoming = new.into_iter().map(Arc::new).collect::<Vec<_>>();
        self.items = Self::retain_promotion(std::mem::take(&mut self.items), &self.opened, &incoming, deduplicated);
        if deduplicated {
            self.items = Self::newest_copies(std::mem::take(&mut self.items));
            self.ids = self.items.iter().map(|item| item.id.clone()).collect();
        }
        if deduplicated {
            self.items.sort_by_key(|item| item.key());
        }
        let incoming = Self::newest_copies(incoming);
        let promoted = Self::retain_promotion(incoming, &self.opened, &self.items, false);
        let batch_work: Vec<Arc<Item>> = promoted
            .iter()
            .filter(|i| i.is_work() && i.kind != "fold")
            .cloned()
            .collect();
        let fresh: Vec<Arc<Item>> = promoted
            .into_iter()
            .filter(|item| {
                let still_open = item.kind == "fold"
                    && self
                        .opened
                        .get(&item.id)
                        .is_some_and(|old| match (&old.fold, &item.fold) {
                            (Some(old), Some(now)) => {
                                (now.through_seq, crate::item::part(&now.through_id))
                                    <= (old.through_seq, crate::item::part(&old.through_id))
                            }
                            _ => false,
                        });
                !still_open && !(item.kind == "fold" && batch_work.iter().any(|work| item.folds(work)))
            })
            .collect();
        let folds: Vec<Arc<Item>> = fresh
            .iter()
            .filter(|item| item.kind == "fold" && !self.find(&item.id).is_some_and(|old| old.same_fold(item)))
            .cloned()
            .collect();
        self.items.retain(|old| {
            !(old.kind != "fold" && old.is_work() && folds.iter().any(|fold| fold.folds(old))
                || old.kind == "fold" && batch_work.iter().any(|work| old.folds(work)))
        });
        let retained_ids: HashSet<String> = self.items.iter().map(|item| item.id.clone()).collect();
        self.ids.retain(|id| retained_ids.contains(id));
        self.ids.extend(fresh.iter().map(|item| item.id.clone()));
        let incoming_ids: HashSet<&str> = fresh.iter().map(|item| item.id.as_str()).collect();
        self.items.retain(|item| !incoming_ids.contains(item.id.as_str()));
        let existing_first = self.first_seq();
        for item in fresh {
            self.insert_shared(item);
        }
        if deduplicated {
            self.items.sort_by_key(|item| item.key());
        }
        let reaches_start = new_min.is_some_and(|min| min <= existing_first.unwrap_or(i64::MAX));
        if let Some(more) = has_more
            && backlog
            && (!self.loaded_once || self.items.len() <= new_len)
            && (more || reaches_start)
        {
            self.has_more = Some(more);
        }
        if backlog {
            self.loaded_once = true;
        }
    }

    fn merge_shared(&mut self, items: Vec<Arc<Item>>) {
        let mut by_id: std::collections::HashMap<String, usize> = self
            .items
            .iter()
            .enumerate()
            .map(|(index, item)| (item.id.clone(), index))
            .collect();
        for item in Self::newest_copies(items) {
            if let Some(index) = by_id.get(&item.id).copied()
                && self.items[index].seq == item.seq
                && self.items[index].part() == item.part()
            {
                if self.items[index].json() != item.json() {
                    self.items[index] = item;
                }
            } else {
                by_id.insert(item.id.clone(), self.items.len());
                self.ids.insert(item.id.clone());
                self.items.push(item);
            }
        }
    }

    fn insert_shared(&mut self, item: Arc<Item>) {
        // A repeated full item replaces the old copy, including changed receipt metadata. Keep its Arc when nothing
        // changed so the runtime's incremental diff stays cheap for append-only pushes.
        if let Some(old) = self
            .items
            .iter_mut()
            .find(|old| old.id == item.id && old.seq == item.seq && old.part() == item.part())
        {
            if old.json() != item.json() {
                *old = item;
            }
            return;
        }
        self.ids.insert(item.id.clone());
        let key = item.key();
        let index = if self.items.last().is_none_or(|last| last.key() <= key) {
            self.items.len()
        } else {
            self.items.partition_point(|i| i.key() <= key)
        };
        self.items.insert(index, item);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn duplicate_cache_keeps_promotion_on_the_newest_copy() {
        let mut reducer = Reducer::new();
        reducer.restore(
            Item::list_from_json(r#"[{"id":"1#0","seq":1,"kind":"text","text":"旧版","supervision_user":true},{"id":"1#0","seq":1,"kind":"text","text":"新版"}]"#).unwrap(),
            Some("h".into()),
            1,
            Some(false),
            false,
        );
        reducer.merge(Vec::new(), false, None);
        assert_eq!(reducer.items().len(), 1);
        assert_eq!(
            serde_json::from_str::<serde_json::Value>(reducer.items()[0].json()).unwrap(),
            serde_json::json!({"id":"1#0","seq":1,"kind":"text","text":"新版","supervision_user":true})
        );
    }

    #[test]
    fn replaced_fold_work_keeps_ids_for_later_pages() {
        let mut reducer = Reducer::new();
        reducer.restore(
            Item::list_from_json(r#"[{"id":"fold:1#0","seq":1,"role":"assistant","kind":"fold","fold":{"through_seq":4,"through_id":"4#0"}}]"#).unwrap(),
            Some("h".into()),
            4,
            Some(false),
            true,
        );
        let first = Item::list_from_json(r#"[{"id":"1#0","seq":1,"role":"assistant","kind":"thinking","text":"第一步"},{"id":"2#0","seq":2,"role":"assistant","kind":"tool_use","tool_name":"Read"}]"#).unwrap();
        reducer.merge(first, false, None);
        assert!(reducer.items().iter().any(|item| item.id == "1#0"));
        assert!(reducer.ids.contains("1#0"));
        let next =
            Item::list_from_json(r#"[{"id":"3#0","seq":3,"role":"assistant","kind":"tool_result","text":"后续"}]"#)
                .unwrap();
        reducer.merge(next, false, None);
        assert_eq!(
            reducer.items().iter().map(|item| item.id.as_str()).collect::<Vec<_>>(),
            ["1#0", "2#0", "3#0"]
        );
        let repeated =
            Item::list_from_json(r#"[{"id":"1#0","seq":1,"role":"assistant","kind":"thinking","text":"更新"}]"#)
                .unwrap();
        reducer.merge(repeated, false, None);
        assert_eq!(reducer.items().len(), 3);
        assert_eq!(reducer.ids.len(), 3);
        assert!(reducer.items()[0].json().contains("更新"));
    }

    #[test]
    fn partial_work_keeps_the_folds_promotion() {
        let mut reducer = Reducer::new();
        reducer.restore(
            Item::list_from_json(r#"[{"id":"fold:2#0","seq":2,"role":"assistant","kind":"fold","fold":{"through_seq":8,"through_id":"8#0","supervision_user":true}}]"#).unwrap(),
            Some("h".into()),
            8,
            Some(false),
            false,
        );
        let incoming =
            Item::list_from_json(r#"[{"id":"2#0","seq":2,"role":"assistant","kind":"thinking","text":"示例步骤"}]"#)
                .unwrap();
        assert!(reducer.items()[0].has_supervision_evidence());
        assert!(reducer.items()[0].folds(&incoming[0]));
        reducer.merge(incoming, false, None);
        assert_eq!(reducer.items().len(), 1);
        assert!(reducer.items()[0].supervision_user);
    }

    #[test]
    fn lightweight_tip_reset_preserves_visible_items_and_has_more_while_reloading() {
        let mut reducer = Reducer::new();
        let initial = Item::list_from_json(
            r#"[{"id":"4900#0","seq":4900,"role":"user","kind":"text","text":"Latest prompt"},{"id":"5000#0","seq":5000,"role":"assistant","kind":"text","text":"Latest reply"}]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: initial,
                history: Some("v1".into()),
                from_seq: None,
                to_seq: Some(5000),
                committed_to_seq: None,
                backlog: true,
                has_more: Some(true),
                more_after: false,
            }),
            Gap::None
        );

        // Lightweight tip-reset (from_seq > 0, empty items, new history) must keep existing items and has_more intact.
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("v2".into()),
                from_seq: Some(5000),
                to_seq: Some(5000),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::Reload
        );
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [4900, 5000]);
        assert_eq!(reducer.has_more(), Some(true));
        assert_eq!(reducer.covered(), 5000);
        assert_eq!(reducer.history(), Some("v1"));
        assert!(reducer.loaded_once());

        // Duplicate in-flight tip-reset for the same pending history must not clear items or trigger another reload.
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("v2".into()),
                from_seq: Some(5000),
                to_seq: Some(5000),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [4900, 5000]);

        // Authoritative replacement page commits the new history cleanly while retaining loaded_once.
        let reloaded = Item::list_from_json(
            r#"[{"id":"4900#0","seq":4900,"role":"user","kind":"text","text":"Latest prompt"},{"id":"5001#0","seq":5001,"role":"assistant","kind":"text","text":"Updated reply"}]"#,
        )
        .unwrap();
        reducer.replace(reloaded, Some("v2".into()), Some(5001), true);
        assert_eq!(reducer.history(), Some("v2"));
        assert_eq!(reducer.covered(), 5001);
        assert_eq!(reducer.has_more(), Some(true));
        assert!(reducer.loaded_once());
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [4900, 5001]);

        // A third history arriving mid-reload re-targets without dropping visible items.
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("v3".into()),
                from_seq: Some(5001),
                to_seq: Some(5001),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::Reload
        );
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("v4".into()),
                from_seq: Some(5002),
                to_seq: Some(5002),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::Reload
        );
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [4900, 5001]);

        // An authoritative latest page for the pending history resolves the reload in place.
        let latest_v4 =
            Item::list_from_json(r#"[{"id":"5002#0","seq":5002,"role":"assistant","kind":"text","text":"V4 reply"}]"#)
                .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: latest_v4,
                history: Some("v4".into()),
                from_seq: None,
                to_seq: Some(5002),
                committed_to_seq: None,
                backlog: true,
                has_more: Some(true),
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.history(), Some("v4"));
        assert_eq!(reducer.covered(), 5002);
        assert_eq!(reducer.has_more(), Some(true));
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [5002]);
    }

    #[test]
    fn committed_to_seq_tracks_stable_watermark_and_reloads_on_synthetic_shrink() {
        let mut reducer = Reducer::new();
        let initial = Item::list_from_json(
            r#"[
              {"id":"6#0","seq":6,"role":"user","kind":"text","text":"prompt"},
              {"id":"7#0","seq":7,"role":"assistant","kind":"thinking","text":"step 1"},
              {"id":"8#0","seq":8,"role":"assistant","kind":"tool_use","tool_use_id":"t1","tool_name":"Read"},
              {"id":"9#0","seq":9,"role":"assistant","kind":"thinking","text":"step 2"},
              {"id":"10#0","seq":10,"role":"assistant","kind":"thinking","text":"step 3"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply_latest(Batch {
                items: initial,
                history: Some("h1".into()),
                from_seq: None,
                to_seq: Some(10),
                committed_to_seq: Some(6),
                backlog: true,
                has_more: Some(true),
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.covered(), 10);
        assert_eq!(reducer.committed_to_seq(), Some(6));
        assert_eq!(reducer.stable_covered(), 6);

        // WS replay omitting committed_to_seq must NOT clear the active synthetic watermark.
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("h1".into()),
                from_seq: Some(10),
                to_seq: Some(10),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.committed_to_seq(), Some(6));
        assert_eq!(reducer.stable_covered(), 6);

        // Incremental read anchored at committed_to_seq whose persisted tail shrank from 10 -> 8 triggers Gap::Reload.
        let shrunk = Item::list_from_json(
            r#"[
              {"id":"7#0","seq":7,"role":"assistant","kind":"thinking","text":"final plan"},
              {"id":"8#0","seq":8,"role":"assistant","kind":"text","text":"final persisted answer"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: shrunk,
                history: Some("h1".into()),
                from_seq: Some(6),
                to_seq: Some(8),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::Reload
        );

        // Authoritative reload drops ghost synthetic items > 8 and clears committed_to_seq.
        let reloaded = Item::list_from_json(
            r#"[
              {"id":"6#0","seq":6,"role":"user","kind":"text","text":"prompt"},
              {"id":"7#0","seq":7,"role":"assistant","kind":"thinking","text":"final plan"},
              {"id":"8#0","seq":8,"role":"assistant","kind":"text","text":"final persisted answer"}
            ]"#,
        )
        .unwrap();
        reducer.replace_with_committed(reloaded, Some("h1".into()), Some(8), None, true);
        assert_eq!(reducer.covered(), 8);
        assert_eq!(reducer.committed_to_seq(), None);
        assert_eq!(reducer.stable_covered(), 8);
        assert_eq!(reducer.items().iter().map(|i| i.seq).collect::<Vec<_>>(), [6, 7, 8]);
    }

    #[test]
    fn authoritative_latest_clears_obsolete_synthetic_steps_while_preserving_older_history() {
        let mut reducer = Reducer::new();
        let older = Item::list_from_json(
            r#"[
              {"id":"1#0","seq":1,"role":"user","kind":"text","text":"old Q"},
              {"id":"2#0","seq":2,"role":"assistant","kind":"text","text":"old A"}
            ]"#,
        )
        .unwrap();
        let initial = Item::list_from_json(
            r#"[
              {"id":"6#0","seq":6,"role":"user","kind":"text","text":"prompt"},
              {"id":"7#synth","seq":7,"role":"assistant","kind":"thinking","text":"live step"},
              {"id":"8#synth","seq":8,"role":"assistant","kind":"thinking","text":"vanishing step"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply_latest(Batch {
                items: initial,
                history: Some("h1".into()),
                from_seq: None,
                to_seq: Some(8),
                committed_to_seq: Some(6),
                backlog: true,
                has_more: Some(true),
                more_after: false,
            }),
            Gap::None
        );
        reducer.older(older, Some(false));
        assert_eq!(reducer.has_more(), Some(false));

        // Authoritative latest page after persistence keeps older committed history [1, 2, 6]
        // and drops vanished synthetic steps [7#synth, 8#synth] cleanly.
        let graduated = Item::list_from_json(
            r#"[
              {"id":"6#0","seq":6,"role":"user","kind":"text","text":"prompt"},
              {"id":"7#real","seq":7,"role":"assistant","kind":"text","text":"real persisted reply"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply_latest(Batch {
                items: graduated,
                history: Some("h1".into()),
                from_seq: None,
                to_seq: Some(7),
                committed_to_seq: None,
                backlog: true,
                has_more: Some(true),
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.covered(), 7);
        assert_eq!(reducer.committed_to_seq(), None);
        assert_eq!(reducer.has_more(), Some(false));
        assert_eq!(
            reducer.items().iter().map(|i| i.id.as_str()).collect::<Vec<_>>(),
            ["1#0", "2#0", "6#0", "7#real"]
        );
    }

    fn synthetic_turn() -> Reducer {
        let mut reducer = Reducer::new();
        let live = Item::list_from_json(
            r#"[
              {"id":"40#0","seq":40,"role":"assistant","kind":"text","text":"previous answer"},
              {"id":"41@live#0","seq":41,"role":"user","kind":"text","text":"question","client_msg_id":"m-1"},
              {"id":"42@live#0","seq":42,"role":"assistant","kind":"thinking","text":"live step"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply_latest(Batch {
                items: live,
                history: Some("h1".into()),
                from_seq: None,
                to_seq: Some(42),
                committed_to_seq: Some(40),
                backlog: true,
                has_more: Some(false),
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.stable_covered(), 40);
        reducer
    }

    fn ids(reducer: &Reducer) -> Vec<&str> {
        reducer.items().iter().map(|i| i.id.as_str()).collect()
    }

    #[test]
    fn incremental_reread_replaces_same_seq_projection_that_changed_id_on_persistence() {
        let mut reducer = synthetic_turn();
        // The persisted copy of the same user line arrives under a new id while the turn grows past the old tip.
        let persisted = Item::list_from_json(
            r#"[
              {"id":"41@disk#0","seq":41,"role":"user","kind":"text","text":"question","client_msg_id":"m-1"},
              {"id":"42@disk#0","seq":42,"role":"assistant","kind":"thinking","text":"step"},
              {"id":"43#0","seq":43,"role":"assistant","kind":"text","text":"answer"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: persisted,
                history: Some("h1".into()),
                from_seq: Some(40),
                to_seq: Some(43),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(ids(&reducer), ["40#0", "41@disk#0", "42@disk#0", "43#0"]);
        assert_eq!(reducer.covered(), 43);
        assert_eq!(reducer.committed_to_seq(), None);
        assert_eq!(reducer.stable_covered(), 43);
    }

    #[test]
    fn capped_incremental_reread_prunes_each_page_and_settles_the_watermark_at_the_end() {
        let mut reducer = synthetic_turn();
        let first = Item::list_from_json(
            r#"[{"id":"41@disk#0","seq":41,"role":"user","kind":"text","text":"question","client_msg_id":"m-1"}]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: first,
                history: Some("h1".into()),
                from_seq: Some(40),
                to_seq: Some(41),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: true,
            }),
            Gap::Fill
        );
        assert_eq!(ids(&reducer), ["40#0", "41@disk#0", "42@live#0"]);
        // The rest of the old tail is not re-read yet: the watermark stays.
        assert_eq!(reducer.committed_to_seq(), Some(40));

        let second = Item::list_from_json(
            r#"[
              {"id":"42@disk#0","seq":42,"role":"assistant","kind":"thinking","text":"step"},
              {"id":"42@disk#1","seq":42,"role":"assistant","kind":"text","text":"answer"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: second,
                history: Some("h1".into()),
                from_seq: Some(41),
                to_seq: Some(42),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(ids(&reducer), ["40#0", "41@disk#0", "42@disk#0", "42@disk#1"]);
        assert_eq!(reducer.committed_to_seq(), None);
        assert_eq!(reducer.stable_covered(), 42);
    }

    #[test]
    fn pushes_above_the_watermark_and_still_synthetic_rereads_keep_what_they_do_not_replace() {
        let mut reducer = synthetic_turn();
        // A live push past the watermark is not a re-read: nothing below it is dropped and the watermark stays.
        let push = Item::list_from_json(
            r#"[{"id":"43@live#0","seq":43,"role":"assistant","kind":"thinking","text":"next live step"}]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: push,
                history: Some("h1".into()),
                from_seq: Some(42),
                to_seq: Some(43),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(ids(&reducer), ["40#0", "41@live#0", "42@live#0", "43@live#0"]);
        assert_eq!(reducer.committed_to_seq(), Some(40));

        // An empty answer proves nothing about the range: keep the projection.
        assert_eq!(
            reducer.apply(Batch {
                items: Vec::new(),
                history: Some("h1".into()),
                from_seq: Some(40),
                to_seq: Some(43),
                committed_to_seq: None,
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(reducer.items().len(), 4);
        assert_eq!(reducer.committed_to_seq(), Some(40));

        // A re-read that is itself still partly synthetic replaces the range and moves the watermark to its own.
        let reread = Item::list_from_json(
            r#"[
              {"id":"41@disk#0","seq":41,"role":"user","kind":"text","text":"question","client_msg_id":"m-1"},
              {"id":"42@disk#0","seq":42,"role":"assistant","kind":"thinking","text":"step"},
              {"id":"43@live#0","seq":43,"role":"assistant","kind":"thinking","text":"next live step"}
            ]"#,
        )
        .unwrap();
        assert_eq!(
            reducer.apply(Batch {
                items: reread,
                history: Some("h1".into()),
                from_seq: Some(40),
                to_seq: Some(43),
                committed_to_seq: Some(42),
                backlog: false,
                has_more: None,
                more_after: false,
            }),
            Gap::None
        );
        assert_eq!(ids(&reducer), ["40#0", "41@disk#0", "42@disk#0", "43@live#0"]);
        assert_eq!(reducer.committed_to_seq(), Some(42));
        assert_eq!(reducer.stable_covered(), 42);
    }
}

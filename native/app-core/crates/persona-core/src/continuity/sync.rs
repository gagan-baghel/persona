//! When a chat asks the hub for lines: immediate catch-up with an in-flight gate, at most eight pages before the
//! latest page instead, reconnect subscriptions, older history and an opened fold's pages. No clocks or transport:
//! the caller runs the requests and reports their results as events.

use serde::{Deserialize, Serialize};

use super::reducer::{Batch, Gap, Reducer};
use crate::item::Item;

/// Catch-up pages before giving up and fetching the latest page.
pub const MAX_FILL_PAGES: u32 = 8;
/// Pages of one opened fold before publishing what arrived.
pub const MAX_RANGE_PAGES: u32 = 100;

/// A request the chat makes.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub enum Request {
    FetchAfter {
        after_seq: i64,
    },
    FetchLatest {
        fold_work: bool,
    },
    /// `since_seq` only once there is a baseline.
    Subscribe {
        since_seq: Option<i64>,
        fold_work: bool,
    },
    FetchOlder {
        before_seq: i64,
        fold_work: bool,
    },
    /// Both ends included; the next page starts after the last item received. `fold_id` names which opening the
    /// page belongs to, so independent folds can be in flight at once; it is `None` for the older single-fold
    /// callers, which keep their behaviour.
    FetchRange {
        #[serde(default)]
        fold_id: Option<String>,
        from_seq: i64,
        through_seq: i64,
    },
}

/// One chat: its items and the requests in flight.
#[derive(Debug, Default)]
pub struct Session {
    reducer: Reducer,
    filling: bool,
    fill_pages: u32,
    fill_cursor: i64,
    /// Gaps and rev moves heard, and how many of them the newest read covers: a read covers what was heard when it
    /// was sent, not when it came back. A move heard while a read is on its way is read again once that read ends.
    heard: u64,
    asked: u64,
    loading_older: bool,
    /// Folds opened by the user, by fold id: iOS opens different folds independently and completes them in either
    /// order (docs/plans/plan-rust-core.md, decision 7), so one opening cannot cancel another.
    openings: std::collections::BTreeMap<String, Opening>,
    /// Whether the chat's items are known complete: the last batch left no gap, and it was a backlog (a page counted
    /// from the end) or the chat was already verified. This is the rule Android derives per client today (#7448);
    /// the core owns it so no client re-implements the reducer's gap logic.
    verified: bool,
}

/// One fold being opened: how far its range reaches, the pages so far and the work they carried.
#[derive(Debug, Default)]
struct Opening {
    through_seq: i64,
    through_id: String,
    pages: u32,
    work: Vec<Item>,
}

/// The result of one event: the gap a batch left and the requests it starts.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Step {
    pub gap: Option<Gap>,
    pub requests: Vec<Request>,
}

impl Session {
    pub fn new() -> Self {
        Self::default()
    }

    pub fn reducer(&self) -> &Reducer {
        &self.reducer
    }

    pub fn restore(
        &mut self,
        items: Vec<Item>,
        history: Option<String>,
        covered: i64,
        has_more: Option<bool>,
        loaded_once: bool,
    ) {
        self.reducer.restore(items, history, covered, has_more, loaded_once);
        self.fill_cursor = 0;
        self.verified = false;
    }

    /// The newest read may miss a line.
    pub fn behind(&self) -> bool {
        self.heard > self.asked
    }

    /// An authoritative HTTP latest page (`GET /items`): omitting `committed_to_seq` clears any synthetic watermark.
    pub fn latest(&mut self, batch: Batch) -> Step {
        let backlog = batch.backlog;
        let gap = self.reducer.apply_latest(batch);
        self.verified = gap == Gap::None && !self.reducer.is_reloading_history() && (backlog || self.verified);
        Step {
            gap: Some(gap),
            requests: self.settle(gap),
        }
    }

    /// The latest page or a push.
    pub fn received(&mut self, batch: Batch) -> Step {
        let backlog = batch.backlog;
        let gap = self.reducer.apply(batch);
        self.verified = gap == Gap::None && !self.reducer.is_reloading_history() && (backlog || self.verified);
        Step {
            gap: Some(gap),
            requests: self.settle(gap),
        }
    }

    /// Whether the chat's items are known complete, as Android's `verified` means it: the last batch left no gap,
    /// and it was a backlog or the chat was already verified.
    pub fn verified(&self) -> bool {
        self.verified
    }

    /// iOS starts a fill as soon as it finds a gap. An already-running fill is not duplicated: its pages re-read
    /// `covered`, and `heard` / `asked` make a move heard in flight get another page when this one ends.
    fn settle(&mut self, gap: Gap) -> Vec<Request> {
        match gap {
            Gap::None => Vec::new(),
            Gap::Fill => {
                self.heard += 1;
                self.continue_fill().requests
            }
            Gap::Reload => vec![Request::FetchLatest { fold_work: true }],
        }
    }

    /// The hub signalled that this chat changed (a rev move, a wake): settle as if a gap were found, recording
    /// that a change was heard so a read in flight is followed by another. This is iOS's `settle(.fill)`
    /// (`AppModel.settle`), which the wire previously could not express (#7448).
    pub fn hub_changed(&mut self) -> Step {
        Step {
            gap: Some(Gap::Fill),
            requests: self.settle(Gap::Fill),
        }
    }

    /// Continues an existing fill, or starts one now from the current stable cursor (`committed_to_seq` if active, else `covered`).
    pub fn continue_fill(&mut self) -> Step {
        if self.filling {
            return Step::default();
        }
        self.filling = true;
        self.fill_pages = 0;
        self.asked = self.heard;
        let start = self.reducer.stable_covered();
        self.fill_cursor = start;
        Step {
            gap: None,
            requests: vec![Request::FetchAfter { after_seq: start }],
        }
    }

    /// A catch-up page. It never carries older-history pagination.
    pub fn after(&mut self, mut batch: Batch) -> Step {
        batch.backlog = false;
        batch.has_more = None;
        let covered_before = self.reducer.covered();
        let cursor_before = if self.filling {
            self.fill_cursor
        } else {
            self.reducer.stable_covered()
        };
        let to_seq = batch.to_seq;
        let contiguous_more = batch.more_after && batch.from_seq.is_some_and(|from| from <= covered_before);
        let gap = self.reducer.apply(batch);
        // Android's catch-up rule (`HubChatRepository.catchUp`): a complete answer with nothing past the covered
        // point verifies the chat again, so a recovered fill restores what a gap cleared. An item beyond `covered`
        // means a live push overtook the page, which is not yet whole.
        self.verified = gap == Gap::None && !self.reducer.is_reloading_history() && !self.overtaken();
        self.fill_pages += 1;
        let progressed = self.reducer.covered() > covered_before
            || to_seq.is_some_and(|to| to > covered_before || to > cursor_before);
        // A late capped page whose range is already covered must not request the same position again.
        let again = gap == Gap::None && self.behind();
        let next_after = if gap == Gap::Fill && contiguous_more {
            to_seq.map_or_else(|| self.reducer.covered(), |to| to.max(self.reducer.stable_covered()))
        } else {
            self.reducer.stable_covered()
        };
        let requests = if gap == Gap::Reload || (gap == Gap::Fill || again) && self.fill_pages >= MAX_FILL_PAGES {
            vec![Request::FetchLatest { fold_work: true }]
        } else if (gap == Gap::Fill && progressed) || again {
            self.fill_cursor = next_after;
            vec![Request::FetchAfter { after_seq: next_after }]
        } else {
            self.finish_fill();
            Vec::new()
        };
        if !requests.is_empty() {
            self.asked = self.heard;
        }
        Step {
            gap: Some(gap),
            requests,
        }
    }

    /// Also called when a catch-up or reload fails or is cancelled, to let the next one start.
    pub fn finish_fill(&mut self) {
        self.filling = false;
        self.fill_pages = 0;
        self.fill_cursor = 0;
        self.reducer.clear_pending_reload();
    }

    /// The latest page fetched instead of filling.
    pub fn reload(&mut self, items: Vec<Item>, history: Option<String>, to_seq: Option<i64>, has_more: bool) -> Step {
        self.reload_with_committed(items, history, to_seq, None, has_more)
    }

    /// Same as [`Session::reload`], preserving the page's optional `committed_to_seq` watermark.
    pub fn reload_with_committed(
        &mut self,
        items: Vec<Item>,
        history: Option<String>,
        to_seq: Option<i64>,
        committed_to_seq: Option<i64>,
        has_more: bool,
    ) -> Step {
        self.reducer
            .replace_with_committed(items, history, to_seq, committed_to_seq, has_more);
        self.finish_fill();
        // A reload that keeps later pushes is not yet whole: Android uses `!overtaken` and asks for another fill
        // (`HubChatRepository.reload`), rather than marking the chat verified.
        self.verified = !self.overtaken();
        Step::default()
    }

    /// Any item past the covered point: a live push overtook the page that was just applied.
    fn overtaken(&self) -> bool {
        self.reducer
            .items()
            .iter()
            .any(|item| item.seq > self.reducer.covered())
    }

    pub fn reconnect(&mut self) -> Step {
        let since = self.reducer.stable_covered();
        Step {
            gap: None,
            requests: vec![Request::Subscribe {
                since_seq: (since > 0).then_some(since),
                fold_work: true,
            }],
        }
    }

    pub fn load_older(&mut self) -> Step {
        if self.loading_older || self.reducer.has_more() != Some(true) {
            return Step::default();
        }
        let Some(first) = self.reducer.first_seq() else {
            return Step::default();
        };
        self.loading_older = true;
        Step {
            gap: None,
            requests: vec![Request::FetchOlder {
                before_seq: first,
                fold_work: true,
            }],
        }
    }

    pub fn older(&mut self, items: Vec<Item>, has_more: bool) -> Step {
        self.reducer.older(items, Some(has_more));
        self.finish_older();
        Step::default()
    }

    /// Also called when an older page fails or is cancelled.
    pub fn finish_older(&mut self) {
        self.loading_older = false;
    }

    /// Opens a fold. Different folds are independent, as on iOS: opening one does not cancel another, and they
    /// complete in either order. Opening the same fold again while it is in flight asks for nothing new.
    pub fn open_fold(&mut self, id: &str) -> Step {
        if self.openings.contains_key(id) {
            return Step::default();
        }
        let Some(item) = self.reducer.find(id).filter(|i| i.kind == "fold") else {
            return Step::default();
        };
        let Some(range) = &item.fold else {
            return Step::default();
        };
        let (seq, through_seq, through_id) = (item.seq, range.through_seq, range.through_id.clone());
        self.openings.insert(
            id.to_owned(),
            Opening {
                through_seq,
                through_id,
                pages: 0,
                work: Vec::new(),
            },
        );
        Step {
            gap: None,
            requests: vec![Request::FetchRange {
                fold_id: Some(id.to_owned()),
                from_seq: seq,
                through_seq,
            }],
        }
    }

    /// A page of an opened fold, named by its fold id. The work is published once, when the last page arrives.
    /// A page for a fold that is not opening is ignored, as before.
    pub fn range(&mut self, fold_id: &str, items: Vec<Item>, more: bool) -> Step {
        // A page without a fold id answers the only opening, which is what the older single-fold callers meant.
        let id = if fold_id.is_empty() {
            match self.openings.len() {
                1 => self.openings.keys().next().expect("one opening").clone(),
                _ => return Step::default(),
            }
        } else {
            fold_id.to_owned()
        };
        // A response for the old range must not unfold over a fold that changed while the request was in flight.
        // Drop its unpublished pages and restart from the fold's current bounds, leaving chat coverage untouched.
        let restart = self.openings.get(&id).and_then(|opening| {
            let item = self.reducer.find(&id).filter(|item| item.kind == "fold")?;
            let range = item.fold.as_ref()?;
            (range.through_seq != opening.through_seq || range.through_id != opening.through_id).then_some((
                item.seq,
                range.through_seq,
                range.through_id.clone(),
            ))
        });
        if let Some((from_seq, through_seq, through_id)) = restart {
            self.openings.insert(
                id.clone(),
                Opening {
                    through_seq,
                    through_id,
                    pages: 0,
                    work: Vec::new(),
                },
            );
            return Step {
                gap: None,
                requests: vec![Request::FetchRange {
                    fold_id: Some(id),
                    from_seq,
                    through_seq,
                }],
            };
        }
        let Some(opening) = self.openings.get_mut(&id) else {
            return Step::default();
        };
        let last = items.last().map(|i| i.seq);
        opening.work.extend(items);
        opening.pages += 1;
        let through_seq = opening.through_seq;
        if more
            && let Some(last) = last
            && opening.pages < MAX_RANGE_PAGES
        {
            return Step {
                gap: None,
                requests: vec![Request::FetchRange {
                    fold_id: Some(id.clone()),
                    from_seq: last + 1,
                    through_seq,
                }],
            };
        }
        let opening = self.openings.remove(&id).expect("the opening was present");
        self.reducer.unfold(&id, opening.work);
        Step::default()
    }

    /// Drops unpublished fold pages after a failure or cancellation. With no id, drops every opening, as when the
    /// chat is closed.
    pub fn cancel_fold(&mut self, fold_id: Option<&str>) {
        match fold_id {
            Some(id) => {
                self.openings.remove(id);
            }
            None => self.openings.clear(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn lightweight_tip_reset_requests_latest_once_and_recovers_after_failed_reload() {
        let mut session = Session::new();
        let initial = Item::list_from_json(
            r#"[{"id":"10#0","seq":10,"role":"user","kind":"text","text":"Hi"},{"id":"11#0","seq":11,"role":"assistant","kind":"text","text":"Hello"}]"#,
        )
        .unwrap();
        let step = session.received(Batch {
            items: initial,
            history: Some("v1".into()),
            from_seq: None,
            to_seq: Some(11),
            committed_to_seq: None,
            backlog: true,
            has_more: Some(true),
            more_after: false,
        });
        assert_eq!(step.gap, Some(Gap::None));
        assert!(session.verified());

        // Tip-reset requests FetchLatest once without clearing items or has_more, and marks session unverified.
        let reset = session.received(Batch {
            items: Vec::new(),
            history: Some("v2".into()),
            from_seq: Some(11),
            to_seq: Some(11),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: false,
        });
        assert_eq!(reset.gap, Some(Gap::Reload));
        assert_eq!(reset.requests, vec![Request::FetchLatest { fold_work: true }]);
        assert!(!session.verified());
        assert_eq!(session.reducer().items().len(), 2);
        assert_eq!(session.reducer().has_more(), Some(true));

        // Duplicate tip-reset (even with backlog=true) while reload is in flight does not re-verify or re-request.
        let dup = session.received(Batch {
            items: Vec::new(),
            history: Some("v2".into()),
            from_seq: Some(11),
            to_seq: Some(11),
            committed_to_seq: None,
            backlog: true,
            has_more: None,
            more_after: false,
        });
        assert_eq!(dup.gap, Some(Gap::None));
        assert!(dup.requests.is_empty());
        assert!(!session.verified());

        // Failed reload clears pending reload state so a subsequent tip-reset retries FetchLatest.
        session.finish_fill();
        let retry = session.received(Batch {
            items: Vec::new(),
            history: Some("v2".into()),
            from_seq: Some(11),
            to_seq: Some(11),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: false,
        });
        assert_eq!(retry.gap, Some(Gap::Reload));
        assert_eq!(retry.requests, vec![Request::FetchLatest { fold_work: true }]);

        // Successful reload commits the new history and restores verified state.
        let reloaded =
            Item::list_from_json(r#"[{"id":"11#0","seq":11,"role":"assistant","kind":"text","text":"Updated"}]"#)
                .unwrap();
        session.reload(reloaded, Some("v2".into()), Some(11), true);
        assert!(session.verified());
        assert_eq!(session.reducer().history(), Some("v2"));
        assert_eq!(session.reducer().has_more(), Some(true));
        assert_eq!(session.reducer().items().len(), 1);
    }

    #[test]
    fn committed_to_seq_anchors_catch_up_and_reconnect_and_recovers_in_place_or_shrunk_reply() {
        let mut session = Session::new();
        let initial = Item::list_from_json(
            r#"[
              {"id":"8#0","seq":8,"role":"user","kind":"text","text":"question"},
              {"id":"9#0","seq":9,"role":"assistant","kind":"thinking","text":"step 1"},
              {"id":"12#0","seq":12,"role":"assistant","kind":"thinking","text":"step 4"}
            ]"#,
        )
        .unwrap();
        let latest = session.latest(Batch {
            items: initial,
            history: Some("h1".into()),
            from_seq: None,
            to_seq: Some(12),
            committed_to_seq: Some(8),
            backlog: true,
            has_more: Some(true),
            more_after: false,
        });
        assert_eq!(latest.gap, Some(Gap::None));
        assert!(session.verified());
        assert_eq!(session.reducer().covered(), 12);
        assert_eq!(session.reducer().committed_to_seq(), Some(8));

        // Reconnect subscribes from committed_to_seq (8), not inflated covered (12).
        let reconnected = session.reconnect();
        assert_eq!(
            reconnected.requests,
            vec![Request::Subscribe {
                since_seq: Some(8),
                fold_work: true,
            }]
        );

        // A gapped live push triggers FetchAfter anchored at committed_to_seq (8), NOT 12.
        let gapped = session.received(Batch {
            items: Item::list_from_json(r#"[{"id":"14#0","seq":14,"role":"user","kind":"text","text":"next"}]"#)
                .unwrap(),
            history: Some("h1".into()),
            from_seq: Some(13),
            to_seq: Some(14),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: false,
        });
        assert_eq!(gapped.gap, Some(Gap::Fill));
        assert_eq!(gapped.requests, vec![Request::FetchAfter { after_seq: 8 }]);

        // Multi-page catch-up starting at 8 advances cleanly to to_seq (12) without looping back to 8,
        // recovering an in-place persisted reply at seq 12 before finishing through seq 14.
        let page1 = session.after(Batch {
            items: Item::list_from_json(
                r#"[
                  {"id":"12#0","seq":12,"role":"assistant","kind":"thinking","text":"step 4"},
                  {"id":"12#1","seq":12,"role":"assistant","kind":"text","text":"full persisted reply"}
                ]"#,
            )
            .unwrap(),
            history: Some("h1".into()),
            from_seq: Some(8),
            to_seq: Some(12),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: true,
        });
        assert_eq!(page1.gap, Some(Gap::Fill));
        assert_eq!(page1.requests, vec![Request::FetchAfter { after_seq: 12 }]);

        let page2 = session.after(Batch {
            items: Item::list_from_json(
                r#"[
                  {"id":"13#0","seq":13,"role":"assistant","kind":"text","text":"done"},
                  {"id":"14#0","seq":14,"role":"user","kind":"text","text":"next"}
                ]"#,
            )
            .unwrap(),
            history: Some("h1".into()),
            from_seq: Some(12),
            to_seq: Some(14),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: false,
        });
        assert_eq!(page2.gap, Some(Gap::None));
        assert!(page2.requests.is_empty());
        assert!(session.verified());
        assert!(
            session.reducer().items().iter().any(|i| i.id == "12#1"),
            "in-place persisted reply at seq 12 must be recovered"
        );
    }

    #[test]
    fn committed_to_seq_zero_subscribes_without_since_seq_and_reloads_on_shrink() {
        let mut session = Session::new();
        let initial = Item::list_from_json(
            r#"[
              {"id":"1#0","seq":1,"role":"user","kind":"text","text":"first"},
              {"id":"5#0","seq":5,"role":"assistant","kind":"thinking","text":"live"}
            ]"#,
        )
        .unwrap();
        session.latest(Batch {
            items: initial,
            history: Some("h1".into()),
            from_seq: None,
            to_seq: Some(5),
            committed_to_seq: Some(0),
            backlog: true,
            has_more: Some(false),
            more_after: false,
        });
        assert_eq!(session.reducer().committed_to_seq(), Some(0));
        assert_eq!(
            session.reconnect().requests,
            vec![Request::Subscribe {
                since_seq: None,
                fold_work: true,
            }]
        );

        // When replay after reconnect shows persisted tail shrank from 5 -> 2, Session reloads cleanly.
        let shrunk = session.received(Batch {
            items: Item::list_from_json(
                r#"[
                  {"id":"1#0","seq":1,"role":"user","kind":"text","text":"first"},
                  {"id":"2#0","seq":2,"role":"assistant","kind":"text","text":"final"}
                ]"#,
            )
            .unwrap(),
            history: Some("h1".into()),
            from_seq: Some(0),
            to_seq: Some(2),
            committed_to_seq: None,
            backlog: false,
            has_more: None,
            more_after: false,
        });
        assert_eq!(shrunk.gap, Some(Gap::Reload));
        assert_eq!(shrunk.requests, vec![Request::FetchLatest { fold_work: true }]);

        let reloaded = session.reload_with_committed(
            Item::list_from_json(
                r#"[
                  {"id":"1#0","seq":1,"role":"user","kind":"text","text":"first"},
                  {"id":"2#0","seq":2,"role":"assistant","kind":"text","text":"final"}
                ]"#,
            )
            .unwrap(),
            Some("h1".into()),
            Some(2),
            None,
            false,
        );
        assert!(reloaded.requests.is_empty());
        assert!(session.verified());
        assert_eq!(session.reducer().covered(), 2);
        assert_eq!(session.reducer().committed_to_seq(), None);
        assert_eq!(
            session.reducer().items().iter().map(|i| i.seq).collect::<Vec<_>>(),
            [1, 2]
        );
    }
}

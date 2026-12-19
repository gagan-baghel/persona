import { describe, expect, it } from '@ohos/hypium';
import { parseWorkspaceRemoval } from '../../../main/ets/core/AgentWorktree';
import { indexReviewMarkdown, REVIEW_PAGE_CHARS } from '../../../main/ets/core/ReviewMarkdownPages';
import { parseReviewSnapshotSummary, reconcileReviewSummary } from '../../../main/ets/core/ReviewShares';

export default function reviewAndReclaimTests(): void {
  describe('ReviewAndReclaim', (): void => {
    it('indexes_an_owner_document_over_four_mib_without_losing_the_last_section', 0, (): void => {
      const source = 'A'.repeat(4 * 1024 * 1024) + '\n# Closing section';
      const pages = indexReviewMarkdown(source);
      expect(pages.length > 1).assertTrue();
      let offset = 0;
      for (const page of pages) {
        expect(page.start).assertEqual(offset);
        expect(page.end > page.start && page.end - page.start <= REVIEW_PAGE_CHARS).assertTrue();
        offset = page.end;
      }
      expect(offset).assertEqual(source.length);
      expect(source.substring(pages[pages.length - 1].start).endsWith('Closing section')).assertTrue();
    });

    it('preserves_a_confirmed_revocation_when_older_details_arrive', 0, (): void => {
      const wire: Record<string, Object> = {};
      wire['id'] = 'review-a';
      wire['status'] = 'active';
      const earlier = parseReviewSnapshotSummary(wire);
      wire['status'] = 'revoked';
      wire['revoked_at'] = '2026-01-12T12:34:56Z';
      const revoked = parseReviewSnapshotSummary(wire);
      expect(reconcileReviewSummary(revoked, earlier).status).assertEqual('revoked');
    });

    it('matches_the_exact_workspace_receipt_and_distinguishes_a_recording_failure', 0, (): void => {
      const item: Record<string, Object> = {};
      item['resource_id'] = 'workspace-a';
      item['resource_kind'] = 'worktree';
      item['removed'] = true;
      const wire: Record<string, Object> = {};
      wire['machine_id'] = 'computer-a';
      wire['items'] = [item];
      expect(parseWorkspaceRemoval(wire, 'computer-a', 'workspace-a', 'worktree').state).assertEqual('removed');
      item['skip_reason'] = 'persistence_failed';
      expect(parseWorkspaceRemoval(wire, 'computer-a', 'workspace-a', 'worktree').state).assertEqual('removed_unrecorded');
      let rejected = false;
      try {
        parseWorkspaceRemoval(wire, 'computer-a', 'workspace-b', 'worktree');
      } catch (_) {
        rejected = true;
      }
      expect(rejected).assertTrue();
    });
  });
}

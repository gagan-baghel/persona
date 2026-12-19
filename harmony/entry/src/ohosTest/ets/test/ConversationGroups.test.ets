import { describe, expect, it } from '@ohos/hypium';
import {
  conversationGroupOf, makeConversationGroup, movedConversationTags, readConversationGroups, sidebarGroups
} from '../../../main/ets/core/ConversationGroups';

export default function conversationGroupTests(): void {
  describe('ConversationGroups', (): void => {
    it('keeps_one_section_per_conversation_and_preserves_unrelated_tags', 0, (): void => {
      const groups = [makeConversationGroup('Travel', 'blue'), makeConversationGroup('Plans', 'green')];
      const tags: string[] = ['Plans', 'Photo', 'Travel'];
      expect(conversationGroupOf(tags, groups)).assertEqual('Travel');
      const sections = sidebarGroups<string[]>([tags, ['Plans'], ['Photo']], groups, (row: string[]): string[] => row);
      expect(sections[0].rows.length).assertEqual(1);
      expect(sections[1].rows.length).assertEqual(1);
      expect(movedConversationTags(tags, groups, 'Plans')?.join(',')).assertEqual('Plans,Photo');
      expect(movedConversationTags(tags, groups, '')?.join(',')).assertEqual('Photo');
      expect(tags.join(',')).assertEqual('Plans,Photo,Travel');
    });

    it('keeps_legacy_groups_read_only_and_rejects_an_eleventh_tag', 0, (): void => {
      const profile: Record<string, Object> = {};
      profile['conversation_tag_filters'] = ['Travel'];
      expect(readConversationGroups(profile).supported).assertFalse();
      expect(readConversationGroups(profile).groups[0].tag).assertEqual('Travel');
      profile['conversation_groups'] = new Array<Object>();
      profile['conversation_groups_conditional'] = true;
      const snapshot = readConversationGroups(profile);
      expect(snapshot.supported).assertTrue();
      expect(snapshot.groups.length).assertEqual(0);
      const full = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'];
      expect(movedConversationTags(full, snapshot.groups, 'Travel') === undefined).assertTrue();
      expect(full.length).assertEqual(10);
    });
  });
}

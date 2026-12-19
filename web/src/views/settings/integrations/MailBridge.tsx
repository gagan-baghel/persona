import type { ModuleMailboxInboxSwitchProps } from "../../../core/module-host";
import { useMailbox, type MailSettingsProps } from "../../../lib/mail";

export function Mail(props: MailSettingsProps) {
  const { mailbox } = useMailbox();
  return mailbox ? <mailbox.Settings {...props} /> : null;
}

export function MailInboxSwitch(props: ModuleMailboxInboxSwitchProps) {
  const { mailbox } = useMailbox();
  return mailbox ? <mailbox.InboxSwitch {...props} /> : null;
}

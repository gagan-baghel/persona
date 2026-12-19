// Shared lazy-loaded UI primitives for Inbox-to-Task dialogs (#24225 P4-24b).
// Imported only inside InboxLinkTaskDialog / InboxCreateTaskDialog chunks so FIRST_SCREEN_BUDGET stays untouched.
import { t } from "../../i18n";
import type { InboxExternalEntity, InboxItem } from "../../lib/inbox";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  entityKey,
  entityRouteHintKey,
  formatEntityDisplay,
  formatInboxSourceDisplay,
} from "./inbox-task-link";

/** Compact header strip showing the exact Inbox item(s) being acted on. */
export function InboxDialogSourceBar({
  items,
  testId,
}: {
  items: readonly InboxItem[];
  testId?: string;
}) {
  if (!items.length) return null;
  if (items.length > 1) {
    return (
      <div
        className="flex items-center gap-2 rounded-control border border-line bg-inset px-2.5 py-2 text-submeta text-ink-2"
        data-testid={testId}
      >
        <Icon name="inbox" size={13} className="shrink-0 text-ink-3" />
        <span className="min-w-0 truncate">{t("inbox-task-link.source_multiple", { count: items.length })}</span>
      </div>
    );
  }
  const source = formatInboxSourceDisplay(items[0]!);
  return (
    <div
      className="flex items-start gap-2.5 rounded-control border border-line bg-inset px-2.5 py-2"
      data-testid={testId}
      data-source-icon={source.icon}
    >
      <span
        aria-hidden="true"
        className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-chip bg-surface text-ink-2 shadow-hairline"
      >
        <Icon name={source.icon} size={12} />
      </span>
      <div className="min-w-0 flex-1">
        <div
          className="truncate text-label font-medium text-ink"
          title={source.title}
        >
          {t("inbox-task-link.source_single", { title: source.title })}
        </div>
        {source.context && (
          <div
            className="mt-0.5 truncate text-submeta text-ink-3"
            title={source.context}
          >
            {source.context}
          </div>
        )}
      </div>
    </div>
  );
}

/** Shared concrete-identity entity selector/summary, mail grouping explanation, and tiered delivery route hint. */
export function InboxEntityBindingDetails({
  entities,
  activeEntity,
  disabled,
  testIdPrefix,
  onSelectEntity,
}: {
  entities: readonly InboxExternalEntity[];
  activeEntity: InboxExternalEntity;
  disabled?: boolean;
  testIdPrefix: "inbox-link" | "inbox-create";
  onSelectEntity: (key: string) => void;
}) {
  const activeKey = entityKey(activeEntity);
  const activeInfo = formatEntityDisplay(activeEntity);

  return (
    <div className="flex flex-col gap-2">
      {entities.length > 1 ? (
        <div
          className="flex flex-col gap-1.5"
          role="radiogroup"
          aria-label={t("inbox-task-link.entity_select_label")}
        >
          {entities.map((entity) => {
            const k = entityKey(entity);
            const on = k === activeKey;
            const info = formatEntityDisplay(entity);
            return (
              <button
                key={k}
                type="button"
                role="radio"
                aria-checked={on}
                disabled={disabled}
                data-testid={`${testIdPrefix}-entity-choice`}
                data-entity-icon={info.icon}
                onClick={() => onSelectEntity(k)}
                className={cx(
                  "flex w-full items-start gap-2.5 rounded-control border px-2.5 py-2 text-left transition-colors",
                  on
                    ? "border-accent bg-surface shadow-hairline"
                    : "border-transparent bg-transparent hover:border-line hover:bg-hover",
                )}
              >
                <span
                  aria-hidden="true"
                  className={cx(
                    "mt-1 size-3.5 shrink-0 rounded-full",
                    on
                      ? "bg-accent inset-ring-3 inset-ring-accent-tint"
                      : "inset-ring-2 inset-ring-line-strong",
                  )}
                />
                <span
                  aria-hidden="true"
                  className={cx(
                    "mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-chip",
                    on ? "bg-accent-tint text-accent-ink" : "bg-field text-ink-3",
                  )}
                >
                  <Icon name={info.icon} size={12} />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span
                      className={cx(
                        "min-w-0 flex-1 truncate text-label",
                        on ? "font-semibold text-ink" : "font-medium text-ink-2",
                      )}
                      title={info.name}
                      data-testid={`${testIdPrefix}-entity-name`}
                    >
                      {info.name}
                    </span>
                    {info.label && (
                      <span
                        className={cx(
                          "shrink-0 rounded-chip px-1.5 py-0.5 text-submeta font-medium",
                          on
                            ? "border border-line bg-inset text-ink-2"
                            : "bg-field text-ink-3",
                        )}
                        data-testid={`${testIdPrefix}-entity-type`}
                      >
                        {info.label}
                      </span>
                    )}
                  </span>
                  {info.detail && (
                    <span
                      className="mt-0.5 block truncate text-submeta text-ink-3"
                      title={info.detail}
                      data-testid={`${testIdPrefix}-entity-detail`}
                    >
                      {info.detail}
                    </span>
                  )}
                </span>
              </button>
            );
          })}
        </div>
      ) : (
        <div
          className="flex items-start gap-2.5 rounded-control border border-line bg-surface px-2.5 py-2"
          data-testid={`${testIdPrefix}-entity-summary`}
          data-entity-icon={activeInfo.icon}
        >
          <span
            aria-hidden="true"
            className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-chip bg-accent-tint text-accent-ink"
          >
            <Icon name={activeInfo.icon} size={13} />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex min-w-0 items-center gap-1.5">
              <span
                className="min-w-0 flex-1 truncate text-label font-semibold text-ink"
                title={activeInfo.name}
                data-testid={`${testIdPrefix}-entity-name`}
              >
                {activeInfo.name}
              </span>
              {activeInfo.label && (
                <span
                  className="shrink-0 rounded-chip border border-line bg-inset px-1.5 py-0.5 text-submeta font-medium text-ink-2"
                  data-testid={`${testIdPrefix}-entity-type`}
                >
                  {activeInfo.label}
                </span>
              )}
            </div>
            {activeInfo.detail && (
              <div
                className="mt-0.5 truncate text-submeta text-ink-3"
                title={activeInfo.detail}
                data-testid={`${testIdPrefix}-entity-detail`}
              >
                {activeInfo.detail}
              </div>
            )}
          </div>
        </div>
      )}

      {activeInfo.isMailThread && (
        <p
          className="flex items-start gap-1.5 text-submeta leading-relaxed text-ink-3"
          data-testid={`${testIdPrefix}-mail-grouping-hint`}
        >
          <Icon name="info" size={12} className="mt-0.5 shrink-0 text-ink-3" />
          <span>{t("inbox-task-link.mail_thread_grouping_hint")}</span>
        </p>
      )}

      <p
        className="flex items-start gap-1.5 text-submeta leading-relaxed text-ink-2"
        data-testid={`${testIdPrefix}-route-hint`}
        data-delivery-route={activeEntity.delivery_route}
      >
        <Icon
          name={activeEntity.delivery_route === "agent_if_live" ? "bolt" : "shield"}
          size={13}
          className="mt-0.5 shrink-0 text-accent-ink"
        />
        <span>{t(entityRouteHintKey(activeEntity.delivery_route))}</span>
      </p>
    </div>
  );
}

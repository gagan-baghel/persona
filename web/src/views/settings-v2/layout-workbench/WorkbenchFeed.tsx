// Non-fullscreen full-site UI components vertical Feed for the Interface Layout workbench.
import { t } from "../../../i18n";
import { Icon } from "../../../ui/icons";
import { COMPOSER_SAVED_PROMPTS_REGION } from "../../chat/composer-saved-prompt-placements";
import { WORKBENCH_DOMAINS } from "../interface-layout-catalog";
import { PrivateSavedPromptsEditor } from "./PrivateSavedPromptsEditor";
import { RegionEditorBody } from "./RegionEditorBody";
import { isRegionSelected } from "./selection";
import type { WorkbenchController } from "./useWorkbenchController";
import {
  formatClients,
  formatManagementLinkText,
  formatManagementLinkTitle,
  SAVED_PROMPTS_MANAGEMENT_LINK,
} from "./workbenchFormatters";

export interface WorkbenchFeedProps {
  controller: WorkbenchController;
}

export function WorkbenchFeed({ controller }: WorkbenchFeedProps) {
  const { navigation, layout, status, edits } = controller;
  const {
    selection,
    feedFilter,
    setFeedFilter,
    openInfoRegionId,
    setOpenInfoRegionId,
    feedCardRefs,
    focusRegion,
    selectControl,
    jumpToManagement,
  } = navigation;
  const {
    assistantName,
    shownManagerId,
    visibleRegions,
    privateResolved,
    totalHiddenCount,
    modifiedRegionCount,
    feedDomains,
    showPrivateSavedPromptsInFeed,
  } = layout;
  const { canResetRegion, canResetPrivate } = status;
  const { handleResetRegion, handleResetPrivateSavedPrompts } = edits;

  const isPrivateActive = isRegionSelected(selection, COMPOSER_SAVED_PROMPTS_REGION);
  const privateSavedPromptsHint = t("settings-ui-layout.slot_composer_saved_prompts_hint", {
    assistant: assistantName,
  });

  return (
    <div className="uil-feed" data-testid="uil-feed">
      <div
        className="uil-feed-bar"
        data-testid="uil-feed-filters"
        role="group"
        aria-label={t("settings-ui-layout.feed_aria")}
      >
        <button
          type="button"
          className="uil-feed-pill"
          data-feed-filter="all"
          aria-pressed={feedFilter === "all"}
          onClick={() => setFeedFilter("all")}
        >
          {t("settings-ui-layout.feed_all", { count: visibleRegions.length + 1 })}
        </button>
        {WORKBENCH_DOMAINS.map((domain) => (
          <button
            key={domain.id}
            type="button"
            className="uil-feed-pill"
            data-feed-filter={domain.id}
            aria-pressed={feedFilter === domain.id}
            onClick={() => setFeedFilter(domain.id)}
          >
            {t(domain.titleKey)}
          </button>
        ))}
        <button
          type="button"
          className="uil-feed-pill"
          data-feed-filter="modified"
          aria-pressed={feedFilter === "modified"}
          onClick={() => setFeedFilter("modified")}
        >
          {t("settings-ui-layout.feed_modified", { count: modifiedRegionCount })}
        </button>
        <button
          type="button"
          className="uil-feed-pill"
          data-feed-filter="hidden"
          aria-pressed={feedFilter === "hidden"}
          onClick={() => setFeedFilter("hidden")}
        >
          {t("settings-ui-layout.feed_hidden", { count: totalHiddenCount })}
        </button>
      </div>

      {feedDomains.length === 0 && !showPrivateSavedPromptsInFeed ? (
        <div className="uil-feed-empty">
          <p className="uil-empty-note">
            {t(feedFilter === "modified" ? "settings-ui-layout.feed_empty_modified" : "settings-ui-layout.filter_empty")}
          </p>
        </div>
      ) : (
        <>
          {feedDomains.map(({ domain, regions }) => (
            <div key={domain.id} className="uil-feed-domain" data-feed-domain={domain.id}>
              <div className="uil-feed-domain-head">
                <span className="uil-feed-domain-title">{t(domain.titleKey)}</span>
                <span className="uil-feed-domain-count">{regions.length}</span>
              </div>

              <div className="uil-feed-cards">
                {regions.map((resolved) => {
                  const { region, modified } = resolved;
                  const regionPlatformHint = t("settings-ui-layout.platforms_hint", {
                    platforms: formatClients(region.clients),
                  });
                  const isActiveCard = isRegionSelected(selection, region.id);
                  const canResetCard = canResetRegion(resolved);

                  return (
                    <section
                      key={region.id}
                      ref={(el) => {
                        feedCardRefs.current.set(region.id, el);
                      }}
                      className="uil-feed-card"
                      data-feed-slot={region.id}
                      data-active={isActiveCard ? "true" : undefined}
                      data-selected-item={isActiveCard && selection.itemId ? selection.itemId : undefined}
                      aria-label={t(region.titleKey)}
                    >
                      <div className="uil-inspector-head">
                        <div className="uil-inspector-title-wrap">
                          <Icon name={region.icon} size={15} stroke={1.9} />
                          <h3 className="uil-inspector-title">{t(region.titleKey)}</h3>
                          {modified && (
                            <span className="uil-modified-dot" title={t("settings-ui-layout.feed_modified_badge")} />
                          )}
                          <div className="uil-info-wrap">
                            <button
                              type="button"
                              className="uil-info-btn"
                              data-testid={isActiveCard ? "uil-platform-info" : undefined}
                              data-slot-info={region.id}
                              aria-label={regionPlatformHint}
                              title={regionPlatformHint}
                              aria-expanded={openInfoRegionId === region.id}
                              onClick={() => setOpenInfoRegionId((cur) => (cur === region.id ? null : region.id))}
                            >
                              <Icon name="info" size={13} />
                            </button>
                            {openInfoRegionId === region.id && (
                              <div className="uil-info-pop" role="tooltip">
                                {regionPlatformHint}
                              </div>
                            )}
                          </div>
                        </div>

                        <div className="uil-inspector-head-actions">
                          <button
                            type="button"
                            className="uil-subtle-btn uil-locate-canvas-btn"
                            data-feed-locate={region.id}
                            onClick={() => focusRegion(region.id, { scrollCanvas: true })}
                          >
                            <Icon name="locate" size={12} stroke={1.9} />
                            <span>{t("settings-ui-layout.feed_locate_canvas")}</span>
                          </button>
                          <button
                            type="button"
                            className="uil-subtle-btn"
                            data-feed-reset={region.id}
                            disabled={!canResetCard}
                            onClick={() => handleResetRegion(resolved)}
                          >
                            {t("settings-ui-layout.reset_slot")}
                          </button>
                        </div>
                      </div>

                      <div
                        className="uil-inspector-body"
                        onClick={(e) => {
                          const row = (e.target as HTMLElement | null)?.closest<HTMLElement>("[data-deck-row]");
                          const rowId = row?.getAttribute("data-deck-row");
                          if (rowId && (selection.regionId !== region.id || selection.itemId !== rowId)) {
                            selectControl(region.id, rowId, { surface: "feed", syncCanvas: true });
                          }
                        }}
                      >
                        <RegionEditorBody
                          resolved={resolved}
                          compact={false}
                          onlyHidden={feedFilter === "hidden"}
                          controller={controller}
                        />
                      </div>
                    </section>
                  );
                })}
              </div>
            </div>
          ))}

          {showPrivateSavedPromptsInFeed && (
            <div
              className="uil-feed-domain"
              data-feed-domain="assistant-private"
              data-testid="uil-private-saved-prompts-section"
            >
              <div className="uil-feed-domain-head">
                <span className="uil-feed-domain-title">
                  {t("settings-ui-layout.private_domain_title", { assistant: assistantName })}
                </span>
                <span className="uil-feed-domain-count">1</span>
              </div>

              <div className="uil-feed-cards">
                <section
                  ref={(el) => {
                    feedCardRefs.current.set(COMPOSER_SAVED_PROMPTS_REGION, el);
                  }}
                  className="uil-feed-card"
                  data-feed-slot={COMPOSER_SAVED_PROMPTS_REGION}
                  data-owner-kind="assistant_private"
                  data-owner-manager={shownManagerId}
                  data-active={isPrivateActive ? "true" : undefined}
                  aria-label={t("settings-ui-layout.slot_composer_saved_prompts")}
                >
                  <div className="uil-inspector-head" data-private-head="true">
                    <div className="uil-inspector-title-wrap">
                      <Icon name="spark" size={15} stroke={1.9} />
                      <h3 className="uil-inspector-title">{t("settings-ui-layout.slot_composer_saved_prompts")}</h3>
                      <span className="uil-private-badge" data-testid="uil-private-owner-badge">
                        <Icon name="lock" size={10} />
                        <span>{t("settings-ui-layout.private_owner_badge", { assistant: assistantName })}</span>
                      </span>
                      {privateResolved.modified && (
                        <span className="uil-modified-dot" title={t("settings-ui-layout.feed_modified_badge")} />
                      )}
                      <div className="uil-info-wrap">
                        <button
                          type="button"
                          className="uil-info-btn"
                          data-slot-info={COMPOSER_SAVED_PROMPTS_REGION}
                          aria-label={privateSavedPromptsHint}
                          title={privateSavedPromptsHint}
                          aria-expanded={openInfoRegionId === COMPOSER_SAVED_PROMPTS_REGION}
                          onClick={() =>
                            setOpenInfoRegionId((cur) =>
                              cur === COMPOSER_SAVED_PROMPTS_REGION ? null : COMPOSER_SAVED_PROMPTS_REGION,
                            )
                          }
                        >
                          <Icon name="info" size={13} />
                        </button>
                        {openInfoRegionId === COMPOSER_SAVED_PROMPTS_REGION && (
                          <div className="uil-info-pop" role="tooltip">
                            {privateSavedPromptsHint}
                          </div>
                        )}
                      </div>
                    </div>

                    <div className="uil-inspector-head-actions">
                      <button
                        type="button"
                        className="uil-setting-link"
                        data-testid="uil-manage-saved-prompts"
                        data-jump-setting="skills"
                        title={formatManagementLinkTitle(SAVED_PROMPTS_MANAGEMENT_LINK, assistantName)}
                        onClick={() =>
                          jumpToManagement(
                            SAVED_PROMPTS_MANAGEMENT_LINK,
                            t("settings-ui-layout.slot_composer_saved_prompts"),
                          )
                        }
                      >
                        <span>{formatManagementLinkText(SAVED_PROMPTS_MANAGEMENT_LINK, assistantName, false)}</span>
                        <Icon name="arrowUpRight" size={11} stroke={2} />
                      </button>
                      <button
                        type="button"
                        className="uil-subtle-btn"
                        data-testid="uil-private-reset"
                        data-feed-reset={COMPOSER_SAVED_PROMPTS_REGION}
                        disabled={!canResetPrivate}
                        onClick={handleResetPrivateSavedPrompts}
                      >
                        {t("settings-ui-layout.reset_slot")}
                      </button>
                    </div>
                  </div>

                  <div className="uil-inspector-body">
                    <PrivateSavedPromptsEditor
                      compact={false}
                      onlyHidden={feedFilter === "hidden"}
                      controller={controller}
                    />
                  </div>
                </section>
              </div>
            </div>
          )}
        </>
      )}
    </div>
  );
}

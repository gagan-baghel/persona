import { useId, useState, type ComponentType, type ReactNode } from "react";
import { t } from "../../i18n";
import { TabPanel, Tabs } from "../../ui/Tabs";
import { ProfileAccess, type ProfileLinkProps } from "./ProfileAccess";

type ProfileTab = "overview" | "appearance" | "settings";

export function ProfilePanels({ overview, appearance, settings, online, managerOnline, Link }: {
  overview: ReactNode;
  appearance: ReactNode;
  settings: ReactNode;
  online: boolean;
  managerOnline: boolean;
  Link: ComponentType<ProfileLinkProps>;
}) {
  const tabId = useId();
  const [tab, setTab] = useState<ProfileTab>("overview");
  const [openedSettings, setOpenedSettings] = useState(false);
  return (
    <>
      <Tabs<ProfileTab> idBase={tabId} label={t("assistant-profile.tabs_label")} value={tab} className="mb-5"
        items={[
          { id: "overview", label: t("assistant-profile.overview_tab") },
          { id: "appearance", label: t("assistant-profile.avatar") },
          { id: "settings", label: t("assistant-profile.settings_tab") },
        ]}
        onChange={(nextTab) => {
          setTab(nextTab);
          if (nextTab === "settings") setOpenedSettings(true);
        }}
      />
      <TabPanel idBase={tabId} id="overview" hidden={tab !== "overview"}>
        {tab === "overview" && (
          <>
            {overview}
            <ProfileAccess key={`${online}/${managerOnline}`} online={online} managerOnline={managerOnline} Link={Link} />
          </>
        )}
      </TabPanel>
      <TabPanel idBase={tabId} id="appearance" hidden={tab !== "appearance"}>
        {tab === "appearance" && appearance}
      </TabPanel>
      <TabPanel idBase={tabId} id="settings" hidden={tab !== "settings"}>
        {openedSettings && settings}
      </TabPanel>
    </>
  );
}

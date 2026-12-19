import { hubServes, moduleFeature } from "../core/module-host";
import { useMailboxEnabled } from "../lib/mail";
import { useStore } from "../lib/store";
import type { IntegrationDetailProps } from "../views/settings/IntegrationDetail";
import { legacyDetailModel, legacyDetailModuleOff, legacyDetailTarget } from "../views/settings/integrations/compat/legacy-catalog-adapter";

const { IntegrationDetail: Detail } = await import("../views/settings/IntegrationDetail");
const noRefresh = () => {};

/** A verified full-access device exercising the detail panels apart from catalog negotiation. */
export function IntegrationDetail(props: Omit<IntegrationDetailProps, "model">) {
  const mail = useMailboxEnabled();
  const lark = useStore((s) => hubServes(moduleFeature("lark"), s));
  const { target, ref } = legacyDetailTarget(props.target, props.target.manager);
  const model = legacyDetailModel(ref, true, noRefresh, false);
  return <Detail {...props} target={target} hasFeishuBot={props.hasFeishuBot ?? lark}
    model={{ ...model, moduleOff: legacyDetailModuleOff(target, mail, lark) }} />;
}

// Whether a finished reply's bar draws a cost card (TurnUsage, #5426), handed down to the reply's words by
// MessageActions: the card names the model that wrote the reply, so the quiet label under the words that only names it
// is not drawn as well (#28697, ReplyModel.tsx). "pending" while the bar has not said yet (its chunk loading, the prices
// asked), so a priced reply never draws the label and then takes it away; "none" for a reply without a bar, without
// usage or without a price, which keeps its label.
import { createContext } from "react";

export type ReplyCard = "none" | "pending" | "card";

export const ReplyCardContext = createContext<ReplyCard>("none");

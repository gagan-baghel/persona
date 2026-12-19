import { createContext, useContext } from "react";

export interface ReviewSourceContextValue {
  sid?: string;
  assistant?: boolean;
}

export const ReviewSourceContext = createContext<ReviewSourceContextValue>({});

export function useReviewSourceContext(): ReviewSourceContextValue {
  return useContext(ReviewSourceContext);
}

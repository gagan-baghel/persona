declare module "*/runtime-sdk/index.js" {
  export interface RuntimeItem {
    seq: number;
    role?: string;
    kind?: string;
    text?: string;
    queued?: boolean;
    wake?: boolean;
    injected?: unknown;
    client_msg_id?: string;
    from?: unknown;
    source?: {
      kind?: string;
    };
    [key: string]: unknown;
  }

  export interface PageParams {
    through_seq?: number;
    from_seq?: number;
    after_seq?: number | null;
    before_seq?: number;
    turns?: number;
    limit?: number;
  }

  export interface PageState {
    history: string;
    toSeq: number;
  }

  export interface PageResult {
    items: RuntimeItem[];
    has_more?: boolean;
    more?: boolean;
    more_after?: boolean;
    history?: string;
    from_seq?: number | null;
    to_seq?: number;
  }

  export function isPagePrompt(item: RuntimeItem): boolean;
  export function page(
    all: readonly RuntimeItem[],
    params: PageParams | undefined,
    state: PageState,
  ): PageResult;
}

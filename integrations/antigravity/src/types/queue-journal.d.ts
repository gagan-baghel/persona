declare module "*/runtime-sdk/lib/queue-journal.js" {
  export interface Input<Marker> {
    text: string;
    images: { mime: string; data: string }[];
    clientMsgId?: string;
    onceId?: string;
    resumeKey?: string;
    dispatch?: Marker;
  }
  export interface Receipt<Echo> {
    clientMsgId?: string;
    onceId?: string;
    echo?: Echo;
  }
  export interface QueueState<Marker, Echo> {
    inputs: Input<Marker>[];
    receipts: Receipt<Echo>[];
  }
  export function createQueueJournal<Marker, Echo>(options: {
    owner: string;
    read(id: string, maxBytes: number): unknown;
    write(id: string, json: string): void;
    validMarker(value: Marker): boolean;
    validEcho(value: Echo): boolean;
  }): {
    restore(id: string): Input<Marker>[];
    replace(id: string, before: Input<Marker>[], after: Input<Marker>[]): void;
    dispatch(id: string, input: Input<Marker>, marker: Marker): void;
    confirm(id: string, matches: Map<Input<Marker>, Echo>): Input<Marker>[] | undefined;
    amend(id: string, updates: Map<string, Echo>): Input<Marker>[] | undefined;
    state(id: string): QueueState<Marker, Echo> | undefined;
    unavailable(id: string): boolean;
    clear(id: string): void;
    lookup(id: string, clientMsgId?: string, onceId?: string): "waiting" | "uncertain" | "confirmed" | "withdrawn" | undefined;
  };
}

import type { HTMLCardRequest } from './AssistantHTMLCard';
import type { ExtensionUIStreamSnapshot, ExtensionViewRecord } from './ExtensionViewTree';

export interface AssistantActionDisplayEntry {
  label: string;
  value: string;
}

/** The read and interaction surface shared by native extension view hosts. */
export interface ExtensionPresentation {
  readonly presentationKey?: string;
  view: ExtensionViewRecord;
  busy: boolean;
  error: string;
  revision: number;
  viewVersion: number;
  lineResultRevision: number;
  readonly htmlExecutionEnabled?: boolean;
  readonly htmlBridgeEnabled?: boolean;
  readonly htmlAnswered?: boolean;
  readonly htmlFallbackText?: string;
  readonly actionRecordText?: string;
  readonly actionRecordEntries?: AssistantActionDisplayEntry[];
  readonly intelligentUIV1?: boolean;
  readonly visualAnswersDensity?: string;
  readonly displayMode?: string;
  readonly dataModel?: Record<string, Object>;
  readonly dataModelRevision?: number;
  readonly isSurfaceReadOnly?: boolean;
  readonly isContextEvidence?: boolean;
  setDataModelValue?(key: string, value: Object | null): boolean;
  applyLocalSetAction?(setTarget: Record<string, Object>): boolean;
  canInteract(): boolean;
  fieldValue(key: string, fallback?: string): string;
  setFieldValue(key: string, value: string, secret?: boolean): void;
  toggleValue(key: string, choice: string): string;
  getSnapshot(): ExtensionUIStreamSnapshot | undefined;
  lineResultFor(key: string): ExtensionViewRecord;
  performAction(key: string, actionId: string, event?: string, ownValues?: ExtensionViewRecord, title?: string): Promise<void>;
  performHTMLAction?(componentKey: string, request: HTMLCardRequest, expectedVersion: number): Promise<boolean>;
  imageBytes(path: string): Promise<ArrayBuffer>;
}

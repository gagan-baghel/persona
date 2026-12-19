// The lazy Markdown worker entry: compiled Markdown (micromark/GFM/CJK/remark-math/rehype-katex/path links) and
// lowlight syntax highlighting run here, off the main thread (ui/markdown-worker-service.ts). Spawned only by
// ui/markdown-worker.ts when a finished block or near code block needs it; tests use the service directly.
import { createMarkdownWorkerService } from "./markdown-worker-service";
import type { MarkdownWorkerReply, MarkdownWorkerRequest } from "./markdown-worker-protocol";

type WorkerScope = {
  postMessage(message: MarkdownWorkerReply): void;
  onmessage: ((event: MessageEvent<MarkdownWorkerRequest>) => void) | null;
};

const scope = self as unknown as WorkerScope;
const service = createMarkdownWorkerService((reply) => scope.postMessage(reply));
scope.onmessage = (event) => service.handle(event.data);

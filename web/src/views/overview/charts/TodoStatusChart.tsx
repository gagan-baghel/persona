// The Todo status donut, fed by the server board projection already held in the store by the global GET /todos read
// (the same TodoBoardProjection the To-dos board uses). It starts no request of its own and stays out until the
// projection is in; the store updates (pushes / writes) re-render the spec through the chart's tween.
import { useStore } from "../../../lib/store";
import { OverviewChart } from "./OverviewChart";
import { todoStatusChart } from "./todo-status";

export function TodoStatusChart() {
  const counts = useStore((s) => s.todoBoard?.counts);
  const item = todoStatusChart(counts);
  if (!item) return null;
  return (
    <div className="-mx-4 mt-3">
      <OverviewChart item={item} />
    </div>
  );
}

import type { State } from "../../lib/store";
import type { TodoBoardCounts, TodoBoardProjection, TodoWriteDelta } from "../../lib/todo-board-wire";

type Boards = Pick<State, "todoBoard" | "boardsByManager" | "scopedTodoBoard" | "todoRead">;

function addCounts(board: TodoBoardProjection, delta: TodoBoardCounts): TodoBoardProjection {
  const counts = { ...board.counts };
  for (const key of Object.keys(delta) as (keyof TodoBoardCounts)[]) counts[key] += delta[key];
  return { ...board, counts };
}

/** A receipt advances only the counts it names. The next list owns placement and membership. */
export function applyTodoCountDelta(
  { todoBoard, boardsByManager, scopedTodoBoard, todoRead }: Boards,
  manager: string | undefined,
  { counts, base_count_revision: base, count_revision: next }: TodoWriteDelta,
): Partial<Boards> | undefined {
  if (!counts || !base || !next) return;
  const revisions = todoRead?.count_revisions_by_manager;
  if (revisions) {
    const owner = manager ?? Object.keys(revisions).find((id) => revisions[id] === base);
    const board = owner && boardsByManager?.[owner];
    if (!owner || !board || revisions[owner] !== base) return;
    return {
      todoBoard: todoBoard && addCounts(todoBoard, counts),
      boardsByManager: { ...boardsByManager, [owner]: addCounts(board, counts) },
      todoRead: { ...todoRead, count_revisions_by_manager: { ...revisions, [owner]: next } },
    };
  }
  if (todoBoard && todoRead?.count_revision === base) {
    return { todoBoard: addCounts(todoBoard, counts), todoRead: { ...todoRead, count_revision: next } };
  }
  if (scopedTodoBoard?.board && scopedTodoBoard.countRevision === base) {
    return { scopedTodoBoard: { ...scopedTodoBoard, board: addCounts(scopedTodoBoard.board, counts), countRevision: next } };
  }
}

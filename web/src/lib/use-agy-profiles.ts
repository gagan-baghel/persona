import { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { loadAgyProfiles, type AgyProfilesResponse } from "./agy-profiles";
import { errorText } from "./api";

export function useAgyProfiles(mid: string, online: boolean) {
  const [revision, retry] = useReducer(value => value + 1, 0);
  const activeMid = useRef(mid);
  const read = useRef(0);
  const write = useRef(0);
  const [savingMid, setSavingMid] = useState<string>();
  const [snapshot, setSnapshot] = useState<{ mid: string; data?: AgyProfilesResponse; error?: string; loading?: boolean }>();
  useEffect(() => {
    activeMid.current = mid;
    setSavingMid(undefined);
    return () => {
      activeMid.current = "";
      write.current++;
    };
  }, [mid]);
  const setData = useCallback((data: AgyProfilesResponse) => {
    if (mid !== activeMid.current) return;
    read.current++;
    write.current++;
    setSnapshot({ mid, data });
    setSavingMid(undefined);
    retry();
  }, [mid]);
  const mutate = async (update: () => Promise<AgyProfilesResponse>) => {
    const sequence = ++write.current;
    read.current++;
    setSavingMid(mid);
    try {
      const data = await update();
      if (sequence !== write.current || mid !== activeMid.current) return false;
      setData(data);
      return true;
    } catch (error) {
      if (sequence !== write.current || mid !== activeMid.current) return false;
      throw error;
    } finally {
      if (sequence === write.current && mid === activeMid.current) setSavingMid(undefined);
    }
  };
  useEffect(() => {
    if (!mid || !online) return;
    const sequence = ++read.current;
    const controller = new AbortController();
    setSnapshot(previous => ({ mid, loading: true, data: previous?.mid === mid ? previous.data : undefined }));
    void loadAgyProfiles(mid, controller.signal).then(data => {
      if (!controller.signal.aborted && sequence === read.current) setSnapshot({ mid, data });
    }, error => {
      if (!controller.signal.aborted && sequence === read.current) setSnapshot(previous => ({ mid, data: previous?.mid === mid ? previous.data : undefined, error: errorText(error) }));
    });
    return () => controller.abort();
  }, [mid, online, revision]);
  return { ...(snapshot?.mid === mid ? snapshot : undefined), saving: savingMid === mid, retry, mutate, setData };
}

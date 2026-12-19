import { api, clientCompatRefusal, isWriteBlockedByCompat, setToken } from 'drill-web/lib/api';
import { createElement } from 'react';
import { createRoot } from 'react-dom/client';
import { initI18n } from 'drill-web/i18n';
import { Toasts } from 'drill-web/ui/atoms';
import { evaluateHubCompat, hubHas, LARK_FEATURE } from 'drill-web/lib/store';

export function legacy(hello: { features: string[] }) {
  return evaluateHubCompat(hello, 2, 1) === null && hubHas(hello.features, 'locale') && !hubHas(hello.features, LARK_FEATURE);
}

export async function prepare(token: string) {
  await initI18n('en');
  setToken(token);
  const editor = document.querySelector('textarea')!;
  editor.value = 'unfinished drill draft';
  localStorage.setItem('draft:drill', editor.value);
  await import('drill-web/app-after-render');
  createRoot(document.body.appendChild(document.createElement('div'))).render(createElement(Toasts));
  await api('/read-settings');
}

export async function exercise() {
  await api('/read-settings').catch(() => null);
  if (clientCompatRefusal()?.code !== 'app_too_old' || !isWriteBlockedByCompat()) return false;
  const blocked = await api('/read-settings', { method: 'PUT', json: { manual: false } })
    .then(() => false, error => error.code === 'app_too_old');
  return blocked && localStorage.getItem('draft:drill') === document.querySelector('textarea')!.value;
}

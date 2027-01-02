import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { paginate } from '../demo/data';
import { createDemoEnvironment, renderRoute } from '../test/route';
import { Route } from './caption-keywords';

afterEach(cleanup);

const keyword = (id: number, text: string) => ({
  id: `CaptionKeyword:${id}`,
  text,
  regexp: false,
  caseSensitive: false,
  services: [],
});
const orange = keyword(1, 'みかん');
const cat = keyword(2, '三毛猫');

const service = { id: 'Service:3273601024', name: 'こたつテスト1', logoUrl: null };

// bufferedScene は、10 時に始まった番組の 90.5 秒の所に出た字幕の場面。recordedScene は、途中の 30 秒が途切れた録画の同じ位置の場面。
const bufferedScene = {
  id: 'buffered',
  keyword: orange,
  source: 'ARIB',
  from: '2026-12-01T10:01:30.500Z',
  text: 'みかんの話題です',
  textBefore: '続いては 冬の味覚',
  textAfter: '',
  recording: null,
  timeshiftProgram: {
    name: '昼の情報ワイド',
    startAt: '2026-12-01T10:00:00Z',
    endAt: '2026-12-01T11:00:00Z',
    promoting: false,
    service,
  },
  expiresAt: '2026-12-02T10:00:00Z',
};
const recordedScene = {
  ...bufferedScene,
  id: 'recorded',
  keyword: cat,
  text: '三毛猫は 十五歳',
  timeshiftProgram: null,
  recording: {
    id: 'Recording:1',
    name: 'どうぶつ散歩',
    startAt: '2026-12-01T10:00:00Z',
    endAt: '2026-12-01T11:00:00Z',
    recordedFrom: '2026-12-01T10:00:00Z',
    gaps: [{ from: '2026-12-01T10:00:10Z', to: '2026-12-01T10:00:40Z', removedSeconds: 30 }],
    service,
  },
  expiresAt: null,
};

// open は、字幕キーワードと場面のある画面を開く。場面は、サーバーと同じく keywordId で絞る。
function open(url: string, role = 'ADMIN') {
  const scenes = [bufferedScene, recordedScene];

  return renderRoute(
    Route,
    '/caption-keywords',
    url,
    createDemoEnvironment({
      viewer: () => ({ id: 'User:1', role }),
      captionKeywords: () => [orange, cat],
      captionScenes: (args: { first: number; after?: string; keywordId?: string | null }) =>
        paginate(
          scenes.filter((scene) => args.keywordId == null || scene.keyword.id === args.keywordId),
          args.first,
          args.after,
        ),
    }),
  );
}

describe('CaptionKeywordsPage', () => {
  test('場面を押すと、タイムシフトはその放送の時刻から、録画は途切れた分を詰めた位置から再生する', async () => {
    await open('/caption-keywords');

    const buffered = await screen.findByRole('link', { name: /みかんの話題です/ });
    expect(buffered.getAttribute('href')).toMatch(/^\/play\/timeshift\/.*3273601024\?/);
    expect(new URL(buffered.getAttribute('href')!, 'http://localhost').searchParams.get('t')).toBe(
      '90',
    );
    const recorded = screen.getByRole('link', { name: '1:00 から再生：三毛猫は 十五歳' });
    expect(new URL(recorded.getAttribute('href')!, 'http://localhost').searchParams.get('t')).toBe(
      '60',
    );
    expect(screen.getAllByText('続いては 冬の味覚')).toHaveLength(2);
  });

  test('URL の字幕キーワードで、場面を絞り込む', async () => {
    await open('/caption-keywords?keyword=CaptionKeyword:2');

    expect(await screen.findByText('どうぶつ散歩')).toBeTruthy();
    expect(screen.queryByText('昼の情報ワイド')).toBeNull();
  });

  test('消した字幕キーワードの URL を開いたら、すべての場面を出す', async () => {
    await open('/caption-keywords?keyword=CaptionKeyword:9');

    expect(await screen.findByText('どうぶつ散歩')).toBeTruthy();
    expect(screen.getByText('昼の情報ワイド')).toBeTruthy();
  });

  test('録画に残すボタンは、予約を作れるユーザーの、タイムシフトの場面だけに出す', async () => {
    await open('/caption-keywords');
    expect(await screen.findAllByRole('button', { name: '録画に残す' })).toHaveLength(1);
    cleanup();

    await open('/caption-keywords', 'VIEWER');
    expect(await screen.findByText('昼の情報ワイド')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '録画に残す' })).toBeNull();
  });

  test('登録し、語を変え、削除できる', async () => {
    const { router } = await renderRoute(
      Route,
      '/caption-keywords',
      '/caption-keywords',
      createDemoEnvironment(),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'キーワードを登録' }));
    const text = () =>
      within(screen.getByRole('dialog')).getByRole('textbox', { name: /知りたい語/ });
    fireEvent.change(text(), { target: { value: 'みかん' } });
    fireEvent.submit(text().closest('form')!);
    await screen.findByRole('tab', { name: 'キーワード' });

    await act(() => router.navigate({ to: '/caption-keywords', search: { manage: true } }));
    fireEvent.click(await screen.findByRole('button', { name: 'みかんの操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '編集' }));
    await waitFor(() => expect((text() as HTMLInputElement).value).toBe('みかん'));
    expect(screen.queryByText(/これまでの場面は一覧から消えます/)).toBeNull();
    fireEvent.change(text(), { target: { value: '三毛猫' } });
    expect(screen.getByText(/これまでの場面は一覧から消えます/)).toBeTruthy();
    fireEvent.submit(text().closest('form')!);
    expect(await screen.findByRole('link', { name: '三毛猫' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'みかん' })).toBeNull();

    fireEvent.click(await screen.findByRole('button', { name: '三毛猫の操作' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: '削除' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: '削除' }),
    );
    expect(await screen.findByText('字幕キーワードはまだありません')).toBeTruthy();
  });
});

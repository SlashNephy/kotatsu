import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';

import { createTestEnvironment, renderWithRouter } from '../test/route';
import { SkippedDuplicateList } from './SkippedDuplicateList';

afterEach(() => {
  cleanup();
});

// program は、スキップした番組か、代わりに録る放送。
function program(id: string, name: string, serviceName: string, startAt: string) {
  return {
    id,
    name,
    startAt,
    endAt: startAt.replace('T12', 'T13'),
    service: {
      id: `Service:${serviceName}`,
      name: serviceName,
      logoUrl: null,
      channelType: { id: 'ChannelType:GR', type: 'GR' },
    },
  };
}

const rules = [{ id: 'Rule:1', name: '灯台の地図' }];

describe('重複でスキップした理由 (#1498)', () => {
  test('スキップした理由ごとに、録った放送局と日時か、代わりに録る放送を出す', async () => {
    const environment = createTestEnvironment(() => ({
      data: {
        viewer: { id: 'User:1', role: 'MEMBER' },
        skippedDuplicates: [
          {
            program: program('Program:1', '夜のニュース', 'こたつテスト1', '2026-11-20T12:00:00Z'),
            rules,
            reason: 'DUPLICATE_TITLE',
            lastRecordedAt: '2026-11-18T13:00:00Z',
            recorded: null,
            instead: null,
            laterEpisode: null,
          },
          {
            program: program('Program:2', '灯台の地図 #2', 'こたつテスト2', '2026-11-20T12:00:00Z'),
            rules,
            reason: 'RECORDED_EPISODE',
            lastRecordedAt: '2026-11-15T13:00:00Z',
            recorded: {
              service: { id: 'Service:BS', name: 'こたつ BS' },
              endAt: '2026-11-15T13:00:00Z',
            },
            instead: null,
            laterEpisode: null,
          },
          {
            program: program('Program:3', '灯台の地図 #3', 'こたつ BS', '2026-11-21T12:00:00Z'),
            rules,
            reason: 'OTHER_BROADCAST',
            lastRecordedAt: null,
            recorded: null,
            instead: {
              id: 'Program:4',
              startAt: '2026-11-20T12:00:00Z',
              service: {
                id: 'Service:GR',
                name: 'こたつテスト1',
                channelType: { id: 'ChannelType:GR', type: 'GR' },
              },
            },
            laterEpisode: null,
          },
          {
            program: program('Program:5', '灯台の地図 #4', 'こたつ BS', '2026-11-22T12:00:00Z'),
            rules,
            reason: 'OTHER_BROADCAST',
            lastRecordedAt: null,
            recorded: null,
            instead: null,
            laterEpisode: null,
          },
        ],
      },
    }));
    await renderWithRouter(<SkippedDuplicateList />, environment);

    expect(await screen.findByText('灯台の地図 に一致。2026/11/18 に録画済み')).toBeTruthy();
    expect(
      screen.getByText('灯台の地図 に一致。同じエピソードを こたつ BS で 2026/11/15 に録画済み'),
    ).toBeTruthy();
    expect(
      screen.getByText(
        /^灯台の地図 に一致。同じエピソードを こたつテスト1 の 11\/20\(金\) 21:00 の放送で録ります$/,
      ),
    ).toBeTruthy();
    expect(screen.getByText('灯台の地図 に一致。同じエピソードを別の放送で録ります')).toBeTruthy();
    // 理由を確認できるよう、代わりに録る放送ともとのルールを開ける (#2559)。
    const instead = screen.getAllByRole('link', { name: '代わりに録る放送' });
    expect(instead).toHaveLength(1);
    expect(instead[0]!.getAttribute('href')).toContain('program=Program%3A4');
    const ruleLinks = screen.getAllByRole('link', { name: 'ルール「灯台の地図」' });
    expect(ruleLinks.length).toBeGreaterThan(0);
    expect(ruleLinks[0]!.getAttribute('href')).toBe('/rules/Rule%3A1');
  });
});

describe('前のエピソードの理由 (#1499)', () => {
  test('前のエピソードとしてスキップした番組に、一番大きい話数を出す', async () => {
    const environment = createTestEnvironment(() => ({
      data: {
        viewer: { id: 'User:1', role: 'MEMBER' },
        skippedDuplicates: [
          {
            program: program('Program:6', '灯台の地図 #2', 'こたつテスト1', '2026-11-20T12:00:00Z'),
            rules,
            reason: 'EARLIER_EPISODE',
            lastRecordedAt: null,
            recorded: null,
            instead: null,
            laterEpisode: 7,
          },
        ],
      },
    }));
    await renderWithRouter(<SkippedDuplicateList />, environment);

    expect(
      await screen.findByText(
        '灯台の地図 に一致。第7話まで録画済みか予約済みなので、前のエピソードです',
      ),
    ).toBeTruthy();
  });
});

describe('録った録画を開く (#2559)', () => {
  test('録った録画が残っていれば開けるようにし、消していれば残っていないことを示す', async () => {
    const recorded = (recording: { id: string } | null) => ({
      service: { id: 'Service:BS', name: 'こたつ BS' },
      endAt: '2026-11-15T13:00:00Z',
      recording,
    });
    const environment = createTestEnvironment(() => ({
      data: {
        viewer: { id: 'User:1', role: 'MEMBER' },
        skippedDuplicates: [
          {
            program: program('Program:1', '灯台の地図 #2', 'こたつテスト1', '2026-11-20T12:00:00Z'),
            rules,
            reason: 'RECORDED_EPISODE',
            lastRecordedAt: null,
            recorded: recorded({ id: 'Recording:1' }),
            instead: null,
            laterEpisode: null,
          },
          {
            program: program('Program:2', '灯台の地図 #3', 'こたつテスト1', '2026-11-21T12:00:00Z'),
            rules,
            reason: 'RECORDED_EPISODE',
            lastRecordedAt: null,
            recorded: recorded(null),
            instead: null,
            laterEpisode: null,
          },
        ],
      },
    }));
    await renderWithRouter(<SkippedDuplicateList />, environment);

    const links = await screen.findAllByRole('link', { name: '録った録画' });
    expect(links).toHaveLength(1);
    expect(links[0]!.getAttribute('href')).toBe('/recordings/Recording%3A1');
    expect(screen.getAllByText('録った録画は残っていません')).toHaveLength(1);
  });
});

describe('ロールごとの予約の操作', () => {
  // renderAs は、スキップした番組が 1 つある一覧を、role のユーザーで出す。reserved は、予約しようとした番組の ID。
  async function renderAs(role: string) {
    const reserved: unknown[] = [];
    const environment = createTestEnvironment((request, variables) => {
      if (request.name === 'SkippedDuplicateListReserveMutation') {
        reserved.push(variables['program']);

        return { data: { createProgramReservation: { id: 'Reservation:1' } } };
      }

      return {
        data: {
          viewer: { id: 'User:1', role },
          skippedDuplicates: [
            {
              program: program(
                'Program:1',
                '夜のニュース',
                'こたつテスト1',
                '2026-11-20T12:00:00Z',
              ),
              rules,
              reason: 'DUPLICATE_TITLE',
              lastRecordedAt: '2026-11-18T13:00:00Z',
              recorded: null,
              instead: null,
              laterEpisode: null,
            },
          ],
        },
      };
    });
    await renderWithRouter(<SkippedDuplicateList />, environment);
    await screen.findByText('灯台の地図 に一致。2026/11/18 に録画済み');

    return reserved;
  }

  test('視聴者には、サーバーが拒否する予約のボタンも、手動で予約する案内も出さない', async () => {
    await renderAs('VIEWER');

    expect(screen.queryByRole('button', { name: '夜のニュースを録画予約' })).toBeNull();
    expect(screen.queryByText(/手動で予約できます/)).toBeNull();
    expect(screen.getByText(/録り直したい番組の予約は、管理者かメンバーが作ります$/)).toBeDefined();
  });

  test.each(['MEMBER', 'ADMIN'])('%s は、案内を読んで予約できる', async (role) => {
    const reserved = await renderAs(role);

    expect(screen.getByText(/手動で予約できます/)).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: '夜のニュースを録画予約' }));

    await waitFor(() => expect(reserved).toEqual(['Program:1']));
  });
});

import { describe, expect, test } from 'vitest';

import { channelDigits, neighborServices, serviceByNumber } from './channels';

const service = (id: string, type: string) => ({ id, channelType: { type } });
const services = [
  service('gr1', 'GR'),
  service('gr2', 'GR'),
  service('gr3', 'GR'),
  service('bs1', 'BS'),
];

describe('neighborServices', () => {
  test.each([
    { name: '真ん中', current: 'gr2', want: { previous: 'gr1', next: 'gr3' } },
    { name: '先頭では、前は末尾へ回る', current: 'gr1', want: { previous: 'gr3', next: 'gr2' } },
    { name: '末尾では、次は先頭へ回る', current: 'gr3', want: { previous: 'gr2', next: 'gr1' } },
    {
      name: '同じ種別にほかのサービスがなければ、どちらもない',
      current: 'bs1',
      want: { previous: null, next: null },
    },
    { name: '知らないサービス', current: 'x', want: { previous: null, next: null } },
  ])('$name', ({ current, want }) => {
    const got = neighborServices(services, current);
    expect({ previous: got.previous?.id ?? null, next: got.next?.id ?? null }).toEqual(want);
  });
});

const gr = (id: string, key: number | null) => ({
  id,
  serviceId: Number(id.replace(/\D/g, '')),
  remoteControlKeyId: key,
  channelType: { type: 'GR' },
});
const bs = (id: string, serviceId: number) => ({
  id,
  serviceId,
  remoteControlKeyId: null,
  channelType: { type: 'BS' },
});

describe('serviceByNumber', () => {
  // 地上波の 1 は 2 局 (NHK 総合 1 と 2 のような、同じボタンの局) で、番組表の順に並ぶ。
  const services = [gr('gr1', 1), gr('gr2', 1), gr('gr4', 4), bs('bs101', 101), bs('bs141', 141)];

  test.each([
    { name: '地上波はリモコンキー ID で選ぶ', current: 'gr4', number: 1, want: 'gr1' },
    { name: '同じ番号の局を見ていれば次へ移る', current: 'gr1', number: 1, want: 'gr2' },
    { name: '同じ番号の最後の局からは先頭へ戻る', current: 'gr2', number: 1, want: 'gr1' },
    { name: 'BS はサービスの番号で選ぶ', current: 'bs101', number: 141, want: 'bs141' },
    { name: 'ほかの種別の局は選ばない', current: 'bs101', number: 4, want: null },
    { name: '番号の局がなければ選ばない', current: 'gr1', number: 9, want: null },
    { name: '見ている局が一覧になければ選ばない', current: 'unknown', number: 1, want: null },
  ])('$name', ({ current, number, want }) => {
    expect(serviceByNumber(services, current, number)?.id ?? null).toBe(want);
  });
});

describe('channelDigits', () => {
  test.each([
    {
      name: '地上波の 4 はすぐ選ぶ',
      digits: '',
      digit: '4',
      terrestrial: true,
      want: { digits: '4', complete: true },
    },
    {
      name: '地上波の 1 は 2 桁目を待つ',
      digits: '',
      digit: '1',
      terrestrial: true,
      want: { digits: '1', complete: false },
    },
    {
      name: '地上波の 1 の後の 2 で 12 を選ぶ',
      digits: '1',
      digit: '2',
      terrestrial: true,
      want: { digits: '12', complete: true },
    },
    {
      name: '地上波の 1 の後の 5 は、5 から入力し直す',
      digits: '1',
      digit: '5',
      terrestrial: true,
      want: { digits: '5', complete: true },
    },
    {
      name: 'BS は 3 桁まで待つ',
      digits: '1',
      digit: '4',
      terrestrial: false,
      want: { digits: '14', complete: false },
    },
    {
      name: 'BS の 3 桁目で選ぶ',
      digits: '14',
      digit: '1',
      terrestrial: false,
      want: { digits: '141', complete: true },
    },
  ])('$name', ({ digits, digit, terrestrial, want }) => {
    expect(channelDigits(digits, digit, terrestrial)).toEqual(want);
  });
});

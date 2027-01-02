import type { Meta, StoryObj } from '@storybook/react-vite';
import { userEvent, within } from 'storybook/test';

import type { DemoRoot } from '../../demo';
import { asViewer, call, merge, withAlternatives } from '../conditions';
import { PageStory } from '../PageStory';

// 競合の比較 (/reservations/conflicts/{id}) の画面 (#2568)。競合、一部のみ、EDCB の予約がチューナーを使うとき、延長中の録画がチューナーを使うとき、
// 優先する予約を選んだ後と無効にした後の試算、視聴者ロールを、Story ごとに並べる。
const meta = {
  title: 'ページ/競合の比較',
  component: PageStory,
  args: { url: '/reservations/conflicts/story' },
  parameters: { layout: 'fullscreen' },
} satisfies Meta<typeof PageStory>;

export default meta;

type Story = StoryObj<typeof meta>;

type Service = { id: string; channelType: { type: string } };
type Entry = Record<string, unknown> & {
  reservation: { name: string; program?: { id: string } };
  trial: Record<string, unknown> | null;
};
type Conflict = { entries: Entry[]; worsened: unknown[]; tuners: Record<string, unknown>[] };

// at は、2 日後の日本時間の 7 時から minutes 分後の時刻。
function at(minutes: number): string {
  const start = new Date(Date.now() + 2 * 86_400_000);
  start.setUTCHours(22, minutes, 0, 0);

  return start.toISOString();
}

// competing は、地上波のチューナー 2 本に、時間の重なる時刻予約を 3 件作り、録れない予約の比較を開く。
// patch を渡すと、比較の応答を変える。デモはマージンを削らず、EDCB の予約もないので、一部のみなどはここで作る。
const competing =
  (patch: (conflict: Conflict) => Conflict = (conflict) => conflict) =>
  (root: DemoRoot): DemoRoot => {
    const services = call<Service[]>(root, 'services').filter(
      (service) => service.channelType.type === 'GR',
    );
    const ids = [
      { name: 'ゆずの朝', from: 0, to: 90 },
      { name: 'みかんニュース', from: 30, to: 90 },
      { name: '湯たんぽ体操', from: 30, to: 60 },
    ].map(
      ({ name, from, to }, i) =>
        call<{ id: string }>(root, 'createTimeReservation', {
          input: {
            service: services[i]?.id,
            startAt: at(from),
            endAt: at(to),
            name,
            settings: { priority: 6 - i },
          },
        }).id,
    );

    return {
      reservationConflict: ({ changes }: { changes: unknown }) =>
        patch(call<Conflict>(root, 'reservationConflict', { reservation: ids[2], changes })),
    };
  };

export const Default: Story = {
  name: '録画できない番組がある',
  args: { overrides: competing() },
};

// withProgram は、予約を番組の予約にする。時刻予約では、別の放送を探せない。
const withProgram = (conflict: Conflict): Conflict => ({
  ...conflict,
  entries: conflict.entries.map((entry) => ({
    ...entry,
    reservation: { ...entry.reservation, program: { id: 'Program:story' } },
  })),
});

export const Alternatives: Story = {
  name: '同じエピソードの別の放送がある',
  args: { overrides: merge(competing(withProgram), withAlternatives('湯たんぽ体操')) },
};

export const Preferred: Story = {
  name: '優先する番組を選んだ',
  args: { overrides: competing() },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(await canvas.findByRole('button', { name: 'この番組を優先する' }));
    await canvas.findByText(/「みかんニュース」/);
  },
};

export const Disabled: Story = {
  name: '予約を無効にした',
  args: { overrides: competing() },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const [first] = await canvas.findAllByRole('button', { name: '無効にする' });
    await userEvent.click(first!);
    await canvas.findByText('競合が解ける見込みです');
  },
};

export const Partial: Story = {
  name: '一部のみ、録画中、EDCB の予約',
  args: {
    overrides: competing((conflict) => ({
      ...conflict,
      entries: conflict.entries.map((entry, i) =>
        i === 0
          ? { ...entry, recording: true }
          : entry.trial?.['state'] === 'CONFLICT'
            ? {
                ...entry,
                trial: { ...entry.trial, state: 'PARTIAL', tuner: 0, plannedStartAt: at(45) },
              }
            : entry,
      ),
      tuners: conflict.tuners.map((tuner, i) =>
        i === 1 ? { ...tuner, blocks: [{ startAt: at(0), endAt: at(30) }] } : tuner,
      ),
    })),
  },
};

export const Overtime: Story = {
  name: '延長中の録画がチューナーを使っている',
  args: {
    overrides: competing((conflict) => ({
      ...conflict,
      entries: conflict.entries.slice(-1).map((entry) => ({
        ...entry,
        trial: { ...entry.trial, state: 'PARTIAL', tuner: 0, plannedStartAt: at(40) },
      })),
      tuners: conflict.tuners.slice(0, 1).map((tuner) => ({
        ...tuner,
        overtimes: conflict.entries.slice(0, 1).map(({ reservation }) => ({
          reservation,
          startAt: at(25),
          endAt: at(40),
        })),
      })),
    })),
  },
};

export const Viewer: Story = {
  name: '視聴者ロール',
  args: { overrides: merge(competing(), asViewer('VIEWER')) },
};

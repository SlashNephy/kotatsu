export type PIDKind = 'video' | 'audio' | 'other' | 'psi' | 'unknown';
export type BroadcastClockPair = {
    pcr: number;
    receivedAt: number;
};
export type BroadcastRatesSnapshot = {
    bps: Record<PIDKind, number> | null;
    totalBps: number | null;
    seconds: number | null;
    drops: number;
    errors: number;
    scrambled: number;
    clock: BroadcastClockPair | null;
};
export declare class BroadcastRates {
    #private;
    constructor(serviceId?: number | null);
    push(chunk: Uint8Array, receivedAt: number): void;
    snapshot(): BroadcastRatesSnapshot;
}

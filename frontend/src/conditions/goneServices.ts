import type { ServiceOption } from './ConditionsFields';

// withSelectedServices は、選択肢のサービスに、ルールが選んでいるのに選択肢の一覧にないサービスを足す。
// 上流から消えたサービス (#1973)、非表示のサービス、管理者が無効にした種別のサービス (設計書 3.1) は一覧に無いので、
// 足さないと、選んでいるのに名前の代わりに ID が出る。
export function withSelectedServices(
  services: readonly ServiceOption[],
  conditions:
    | {
        readonly services: readonly ServiceOption[];
        readonly excludeServices: readonly ServiceOption[];
      }
    | null
    | undefined,
): readonly ServiceOption[] {
  if (conditions == null) {
    return services;
  }
  const known = new Set(services.map((service) => service.id));
  const gone: ServiceOption[] = [];
  for (const service of [...conditions.services, ...conditions.excludeServices]) {
    if (!known.has(service.id)) {
      known.add(service.id);
      gone.push(service);
    }
  }

  return gone.length === 0 ? services : [...services, ...gone];
}

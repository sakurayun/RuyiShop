import { LegalPage } from "~/components/legal-page"

export function meta() {
  return [{ title: "隐私政策" }]
}

export default function PrivacyPage() {
  return <LegalPage docKey="privacy" />
}

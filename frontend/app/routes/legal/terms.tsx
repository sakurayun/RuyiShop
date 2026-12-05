import { LegalPage } from "~/components/legal-page"

export function meta() {
  return [{ title: "用户协议" }]
}

export default function TermsPage() {
  return <LegalPage docKey="terms" />
}

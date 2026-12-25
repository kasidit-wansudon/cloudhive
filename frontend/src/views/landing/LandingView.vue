<script setup lang="ts">
import { RouterLink } from 'vue-router'
import {
  Shield,
  Users,
  CreditCard,
  BarChart3,
  Zap,
  Globe,
  Check,
  ArrowRight,
  ChevronRight,
} from 'lucide-vue-next'

const repo = 'https://github.com/kasidit-wansudon/cloudhive'

const features = [
  { icon: Users, title: 'Organizations and roles', description: 'Every organization sees only its own data. Owners, admins, members and viewers each get their own rights, and people can belong to several organizations.' },
  { icon: CreditCard, title: 'Plans and billing', description: 'Change, cancel and resume plans, monthly or yearly, with member limits per plan. No payment provider is connected, so nothing is ever charged.' },
  { icon: Shield, title: 'Sign-in and security', description: 'E-mail and password, Google, GitHub or Microsoft. Two-factor codes with recovery codes, and sessions that end everywhere when you sign out.' },
  { icon: BarChart3, title: 'Dashboards', description: 'Members, activity and cost for each organization. Platform admins see growth, monthly revenue and churn across all of them.' },
  { icon: Zap, title: 'One REST API', description: 'The same JSON API is written twice: as a TypeScript Cloudflare Worker, which runs this site, and as a Go server with PostgreSQL.' },
  { icon: Globe, title: 'Audit log', description: 'Sign-ins, invitations, role and plan changes are recorded with time and person. Platform admins can filter and export them.' },
]

const plans = [
  {
    name: 'Starter',
    price: '$29',
    period: '/month',
    description: 'For growing teams.',
    features: ['Up to 25 members'],
    popular: true,
  },
  {
    name: 'Professional',
    price: '$99',
    period: '/month',
    description: 'For scaling businesses.',
    features: ['Unlimited members'],
    popular: false,
  },
  {
    name: 'Enterprise',
    price: '$299',
    period: '/month',
    description: 'For large organizations.',
    features: ['Unlimited members'],
    popular: false,
  },
]

const stats = [
  { value: '4', label: 'Roles' },
  { value: '4', label: 'Plans to try' },
  { value: '2', label: 'Backends, one API' },
  { value: '$0', label: 'Ever charged' },
]
</script>

<template>
  <div class="min-h-screen bg-white">
    <!-- Navigation -->
    <nav class="fixed inset-x-0 top-0 z-50 border-b border-gray-100 bg-white/80 backdrop-blur-lg">
      <div class="mx-auto flex max-w-7xl items-center justify-between px-6 py-4">
        <div class="flex items-center gap-2 text-xl font-bold text-brand-600">
          <div class="flex h-8 w-8 items-center justify-center rounded-lg bg-brand-600 text-white">
            <span class="text-sm font-bold">C</span>
          </div>
          CloudHive
        </div>
        <div class="hidden items-center gap-8 md:flex">
          <a href="#features" class="text-sm font-medium text-gray-600 transition-colors hover:text-gray-900">Features</a>
          <a href="#pricing" class="text-sm font-medium text-gray-600 transition-colors hover:text-gray-900">Pricing</a>
          <a :href="repo" class="text-sm font-medium text-gray-600 transition-colors hover:text-gray-900">Source</a>
        </div>
        <div class="flex items-center gap-3">
          <RouterLink to="/login" class="text-sm font-medium text-gray-700 transition-colors hover:text-gray-900">Sign in</RouterLink>
          <RouterLink to="/register" class="btn-primary text-sm">Get Started <ArrowRight class="ml-1 h-3.5 w-3.5" /></RouterLink>
        </div>
      </div>
    </nav>

    <!-- Hero Section -->
    <section class="relative overflow-hidden pb-20 pt-32">
      <div class="absolute inset-0 bg-gradient-to-b from-brand-50/50 to-transparent" />
      <div class="absolute left-1/2 top-0 -translate-x-1/2">
        <div class="h-[500px] w-[800px] rounded-full bg-brand-100/30 blur-3xl" />
      </div>
      <div class="relative mx-auto max-w-7xl px-6 text-center">
        <div class="mb-6 inline-flex items-center gap-2 rounded-full border border-brand-200 bg-brand-50 px-4 py-1.5 text-sm font-medium text-brand-700">
          <Zap class="h-3.5 w-3.5" /> A working demo, open source
        </div>
        <h1 class="mx-auto max-w-4xl text-4xl font-bold tracking-tight text-gray-900 sm:text-6xl lg:text-7xl">
          The platform for
          <span class="bg-gradient-to-r from-brand-600 to-accent-600 bg-clip-text text-transparent">multi-tenant SaaS</span>
        </h1>
        <p class="mx-auto mt-6 max-w-2xl text-lg text-gray-600 sm:text-xl">
          Organizations, roles, plans, sign-in and dashboards: the parts every SaaS product needs, working together in one demo you can try and read.
        </p>
        <div class="mt-10 flex items-center justify-center gap-4">
          <RouterLink to="/register" class="btn-primary px-8 py-3 text-base">
            Try it free <ArrowRight class="ml-2 h-4 w-4" />
          </RouterLink>
          <a href="#features" class="btn-secondary px-8 py-3 text-base">
            See Features <ChevronRight class="ml-1 h-4 w-4" />
          </a>
        </div>

        <!-- Stats Bar -->
        <div class="mx-auto mt-16 grid max-w-3xl grid-cols-2 gap-8 rounded-2xl border border-gray-200 bg-white p-8 shadow-sm sm:grid-cols-4">
          <div v-for="stat in stats" :key="stat.label" class="text-center">
            <p class="text-2xl font-bold text-gray-900 sm:text-3xl">{{ stat.value }}</p>
            <p class="mt-1 text-sm text-gray-500">{{ stat.label }}</p>
          </div>
        </div>
      </div>
    </section>

    <!-- Features Section -->
    <section id="features" class="bg-gray-50 py-24">
      <div class="mx-auto max-w-7xl px-6">
        <div class="text-center">
          <p class="text-sm font-semibold uppercase tracking-wide text-brand-600">Features</p>
          <h2 class="mt-2 text-3xl font-bold text-gray-900 sm:text-4xl">What is in the demo</h2>
          <p class="mx-auto mt-4 max-w-2xl text-lg text-gray-600">
            Everything listed here works on this site. Create an account and try it.
          </p>
        </div>

        <div class="mt-16 grid gap-8 sm:grid-cols-2 lg:grid-cols-3">
          <div
            v-for="feature in features"
            :key="feature.title"
            class="group rounded-xl border border-gray-200 bg-white p-8 transition-all hover:border-brand-200 hover:shadow-lg"
          >
            <div class="flex h-12 w-12 items-center justify-center rounded-xl bg-brand-50 text-brand-600 transition-colors group-hover:bg-brand-100">
              <component :is="feature.icon" class="h-6 w-6" />
            </div>
            <h3 class="mt-5 text-lg font-semibold text-gray-900">{{ feature.title }}</h3>
            <p class="mt-2 text-sm leading-relaxed text-gray-600">{{ feature.description }}</p>
          </div>
        </div>
      </div>
    </section>

    <!-- Pricing Section -->
    <section id="pricing" class="py-24">
      <div class="mx-auto max-w-7xl px-6">
        <div class="text-center">
          <p class="text-sm font-semibold uppercase tracking-wide text-brand-600">Pricing</p>
          <h2 class="mt-2 text-3xl font-bold text-gray-900 sm:text-4xl">Example plans</h2>
          <p class="mx-auto mt-4 max-w-2xl text-lg text-gray-600">
            The prices are examples and nothing is charged. You start on the free plan with up to 5 members and can switch at any time.
          </p>
        </div>

        <div class="mt-16 grid gap-8 lg:grid-cols-3">
          <div
            v-for="plan in plans"
            :key="plan.name"
            class="relative rounded-2xl border-2 bg-white p-8 transition-shadow hover:shadow-xl"
            :class="plan.popular ? 'border-brand-500 shadow-lg' : 'border-gray-200'"
          >
            <div v-if="plan.popular" class="absolute -top-4 left-1/2 -translate-x-1/2">
              <span class="inline-flex items-center gap-1 rounded-full bg-brand-600 px-4 py-1 text-sm font-semibold text-white shadow-sm">
                <Zap class="h-3.5 w-3.5" /> Recommended
              </span>
            </div>
            <h3 class="text-xl font-bold text-gray-900">{{ plan.name }}</h3>
            <p class="mt-2 text-sm text-gray-500">{{ plan.description }}</p>
            <div class="mt-6">
              <span class="text-4xl font-bold text-gray-900">{{ plan.price }}</span>
              <span class="text-gray-500">{{ plan.period }}</span>
            </div>
            <ul class="mt-8 space-y-3">
              <li v-for="feature in plan.features" :key="feature" class="flex items-center gap-3 text-sm text-gray-600">
                <Check class="h-4 w-4 flex-shrink-0 text-green-500" />
                {{ feature }}
              </li>
            </ul>
            <RouterLink
              to="/register"
              class="mt-8 block w-full rounded-lg py-3 text-center text-sm font-semibold transition-colors"
              :class="plan.popular ? 'bg-brand-600 text-white hover:bg-brand-700' : 'border border-gray-300 text-gray-700 hover:bg-gray-50'"
            >
              Try this plan
            </RouterLink>
          </div>
        </div>
      </div>
    </section>

    <!-- CTA Section -->
    <section class="bg-gradient-to-r from-brand-600 via-brand-700 to-accent-700 py-20">
      <div class="mx-auto max-w-4xl px-6 text-center">
        <h2 class="text-3xl font-bold text-white sm:text-4xl">See how it works</h2>
        <p class="mx-auto mt-4 max-w-xl text-lg text-brand-100">
          Create an organization, invite someone and change a plan. It takes a minute, and you can delete the account afterwards.
        </p>
        <div class="mt-8 flex items-center justify-center gap-4">
          <RouterLink to="/register" class="inline-flex items-center gap-2 rounded-lg bg-white px-8 py-3 text-base font-semibold text-brand-700 shadow-sm transition-colors hover:bg-brand-50">
            Create an account <ArrowRight class="h-4 w-4" />
          </RouterLink>
          <a :href="repo" class="inline-flex items-center gap-2 rounded-lg border border-white/30 px-8 py-3 text-base font-semibold text-white transition-colors hover:bg-white/10">
            Read the code
          </a>
        </div>
      </div>
    </section>

    <!-- Footer -->
    <footer class="border-t border-gray-200 bg-gray-50 py-12">
      <div class="mx-auto max-w-7xl px-6">
        <div class="grid gap-8 sm:grid-cols-3">
          <div>
            <div class="flex items-center gap-2 text-lg font-bold text-gray-900">
              <div class="flex h-7 w-7 items-center justify-center rounded-md bg-brand-600 text-white">
                <span class="text-xs font-bold">C</span>
              </div>
              CloudHive
            </div>
            <p class="mt-3 text-sm text-gray-500">A demo of a multi-tenant SaaS application.</p>
          </div>
          <div>
            <h4 class="text-sm font-semibold text-gray-900">Product</h4>
            <ul class="mt-3 space-y-2">
              <li><a href="#features" class="text-sm text-gray-500 hover:text-gray-700">Features</a></li>
              <li><a href="#pricing" class="text-sm text-gray-500 hover:text-gray-700">Pricing</a></li>
            </ul>
          </div>
          <div>
            <h4 class="text-sm font-semibold text-gray-900">Project</h4>
            <ul class="mt-3 space-y-2">
              <li><a :href="repo" class="text-sm text-gray-500 hover:text-gray-700">Source code</a></li>
              <li><a :href="`${repo}/tree/main/docs`" class="text-sm text-gray-500 hover:text-gray-700">Documentation</a></li>
              <li><a :href="`${repo}/issues`" class="text-sm text-gray-500 hover:text-gray-700">Report a problem</a></li>
            </ul>
          </div>
        </div>
        <div class="mt-10 border-t border-gray-200 pt-8 text-center text-sm text-gray-500">
          &copy; {{ new Date().getFullYear() }} CloudHive. MIT License.
        </div>
      </div>
    </footer>
  </div>
</template>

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

const features = [
  { icon: Users, title: 'Multi-Tenant Architecture', description: 'Isolate data and configurations per tenant with zero-trust boundaries. Full control over user roles and permissions.' },
  { icon: CreditCard, title: 'Built-in Billing', description: 'Integrated subscription management with Stripe. Usage-based billing, invoicing, and plan management out of the box.' },
  { icon: Shield, title: 'Enterprise Security', description: 'SSO/SAML support, MFA, audit logs, and compliance-ready infrastructure. SOC 2 and GDPR compliant.' },
  { icon: BarChart3, title: 'Analytics Dashboard', description: 'Real-time metrics on MRR, churn, user activity, and tenant health. Make data-driven decisions.' },
  { icon: Zap, title: 'API-First Design', description: 'Comprehensive REST API with SDKs. Webhook support for event-driven architectures. Rate limiting included.' },
  { icon: Globe, title: 'Global Scale', description: 'Deploy to any region with edge caching. Multi-region database replication and automatic failover.' },
]

const plans = [
  {
    name: 'Starter',
    price: '$29',
    period: '/month',
    description: 'Perfect for small teams getting started.',
    features: ['Up to 25 users', '10 GB storage', '50K API calls/month', 'Email support', 'Basic analytics'],
    cta: 'Start free trial',
    popular: false,
  },
  {
    name: 'Professional',
    price: '$99',
    period: '/month',
    description: 'For growing businesses that need more.',
    features: ['Unlimited users', '100 GB storage', '500K API calls/month', 'Priority support', 'Advanced analytics', 'SSO & SAML', 'Audit logs'],
    cta: 'Start free trial',
    popular: true,
  },
  {
    name: 'Enterprise',
    price: '$299',
    period: '/month',
    description: 'For large organizations with custom needs.',
    features: ['Everything in Pro', 'Unlimited storage', 'Unlimited API calls', 'Dedicated support', 'Custom integrations', 'SLA guarantee', 'On-premise option'],
    cta: 'Contact sales',
    popular: false,
  },
]

const stats = [
  { value: '10K+', label: 'Active Teams' },
  { value: '99.99%', label: 'Uptime SLA' },
  { value: '50M+', label: 'API Calls/Day' },
  { value: '<50ms', label: 'Avg Latency' },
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
          <a href="#" class="text-sm font-medium text-gray-600 transition-colors hover:text-gray-900">Docs</a>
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
          <Zap class="h-3.5 w-3.5" /> Now with SOC 2 compliance
        </div>
        <h1 class="mx-auto max-w-4xl text-5xl font-bold tracking-tight text-gray-900 sm:text-6xl lg:text-7xl">
          The platform for
          <span class="bg-gradient-to-r from-brand-600 to-accent-600 bg-clip-text text-transparent">multi-tenant SaaS</span>
        </h1>
        <p class="mx-auto mt-6 max-w-2xl text-lg text-gray-600 sm:text-xl">
          Build, launch, and scale your SaaS product with built-in multi-tenancy, billing, auth, and analytics. Ship weeks faster with CloudHive.
        </p>
        <div class="mt-10 flex items-center justify-center gap-4">
          <RouterLink to="/register" class="btn-primary px-8 py-3 text-base">
            Start Building Free <ArrowRight class="ml-2 h-4 w-4" />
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
          <h2 class="mt-2 text-3xl font-bold text-gray-900 sm:text-4xl">Everything you need to ship SaaS</h2>
          <p class="mx-auto mt-4 max-w-2xl text-lg text-gray-600">
            From authentication to billing, CloudHive handles the platform complexity so you can focus on your product.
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
          <h2 class="mt-2 text-3xl font-bold text-gray-900 sm:text-4xl">Simple, transparent pricing</h2>
          <p class="mx-auto mt-4 max-w-2xl text-lg text-gray-600">
            Start free, scale as you grow. All plans include a 14-day free trial with no credit card required.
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
                <Zap class="h-3.5 w-3.5" /> Most Popular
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
              {{ plan.cta }}
            </RouterLink>
          </div>
        </div>
      </div>
    </section>

    <!-- CTA Section -->
    <section class="bg-gradient-to-r from-brand-600 via-brand-700 to-accent-700 py-20">
      <div class="mx-auto max-w-4xl px-6 text-center">
        <h2 class="text-3xl font-bold text-white sm:text-4xl">Ready to build your SaaS?</h2>
        <p class="mx-auto mt-4 max-w-xl text-lg text-brand-100">
          Join thousands of teams who trust CloudHive for their multi-tenant infrastructure. Start building in minutes.
        </p>
        <div class="mt-8 flex items-center justify-center gap-4">
          <RouterLink to="/register" class="inline-flex items-center gap-2 rounded-lg bg-white px-8 py-3 text-base font-semibold text-brand-700 shadow-sm transition-colors hover:bg-brand-50">
            Get Started Free <ArrowRight class="h-4 w-4" />
          </RouterLink>
          <a href="#" class="inline-flex items-center gap-2 rounded-lg border border-white/30 px-8 py-3 text-base font-semibold text-white transition-colors hover:bg-white/10">
            Talk to Sales
          </a>
        </div>
      </div>
    </section>

    <!-- Footer -->
    <footer class="border-t border-gray-200 bg-gray-50 py-12">
      <div class="mx-auto max-w-7xl px-6">
        <div class="grid gap-8 sm:grid-cols-2 lg:grid-cols-4">
          <div>
            <div class="flex items-center gap-2 text-lg font-bold text-gray-900">
              <div class="flex h-7 w-7 items-center justify-center rounded-md bg-brand-600 text-white">
                <span class="text-xs font-bold">C</span>
              </div>
              CloudHive
            </div>
            <p class="mt-3 text-sm text-gray-500">The complete platform for building multi-tenant SaaS applications.</p>
          </div>
          <div>
            <h4 class="text-sm font-semibold text-gray-900">Product</h4>
            <ul class="mt-3 space-y-2">
              <li><a href="#features" class="text-sm text-gray-500 hover:text-gray-700">Features</a></li>
              <li><a href="#pricing" class="text-sm text-gray-500 hover:text-gray-700">Pricing</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Documentation</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Changelog</a></li>
            </ul>
          </div>
          <div>
            <h4 class="text-sm font-semibold text-gray-900">Company</h4>
            <ul class="mt-3 space-y-2">
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">About</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Blog</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Careers</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Contact</a></li>
            </ul>
          </div>
          <div>
            <h4 class="text-sm font-semibold text-gray-900">Legal</h4>
            <ul class="mt-3 space-y-2">
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Privacy</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Terms</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Security</a></li>
              <li><a href="#" class="text-sm text-gray-500 hover:text-gray-700">Status</a></li>
            </ul>
          </div>
        </div>
        <div class="mt-10 border-t border-gray-200 pt-8 text-center text-sm text-gray-500">
          &copy; {{ new Date().getFullYear() }} CloudHive. All rights reserved.
        </div>
      </div>
    </footer>
  </div>
</template>

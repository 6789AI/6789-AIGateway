/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

export type TroubleshootingEntry = {
  id: string
  title: string
  cause: string
  steps: readonly string[]
  keywords?: readonly string[]
  sourceUrl?: string
}

export const TROUBLESHOOTING_ENTRIES: readonly TroubleshootingEntry[] = [
  {
    id: '400',
    title: 'Bad Request',
    cause: 'The request body is malformed or contains an invalid parameter.',
    steps: [
      'Check the error message for the field to fix, and verify the request format for the endpoint and model.',
    ],
    keywords: ['invalid_request', 'invalid JSON', 'validation error'],
  },
  {
    id: '401',
    title: 'Unauthorized',
    cause: 'The API key is missing, invalid, expired, or revoked.',
    steps: [
      'Check the API key and send it using the authentication header required by the endpoint.',
    ],
    keywords: ['invalid_api_key', 'authentication failed', 'bearer token'],
  },
  {
    id: '403',
    title: 'Forbidden',
    cause: 'A permission, access policy, or quota blocked the request.',
    steps: [
      'Check the key permissions, model access, and available quota for the account and token.',
    ],
    keywords: ['access_denied', 'permission denied', 'IP restriction'],
  },
  {
    id: '404',
    title: 'Not Found',
    cause: 'The API path or requested resource could not be found.',
    steps: [
      'Verify the base URL, endpoint path, and the model or resource ID.',
    ],
    keywords: ['not_found', 'unknown endpoint', 'invalid URL'],
  },
  {
    id: '413',
    title: 'Content Too Large',
    cause:
      'The request body exceeds a size limit on the proxy, gateway, or provider.',
    steps: [
      'Compress attachments or reduce the amount of data sent in one request.',
    ],
    keywords: ['payload too large', 'request entity too large', 'upload limit'],
  },
  {
    id: '429',
    title: 'Too Many Requests',
    cause: 'The gateway or provider applied a rate or concurrency limit.',
    steps: [
      'Reduce concurrency and wait for the Retry-After interval if the response includes it.',
    ],
    keywords: ['rate_limit_exceeded', 'rate limited', 'RPM', 'TPM'],
  },
  {
    id: '500',
    title: 'Internal Server Error',
    cause:
      'A server encountered an unexpected error while processing the request.',
    steps: [
      'If the error keeps occurring, send the request ID and timestamp to the gateway administrator.',
    ],
    keywords: ['internal_error', 'server error'],
  },
  {
    id: '502',
    title: 'Bad Gateway',
    cause: 'The gateway could not obtain a valid response from the provider.',
    steps: [
      'Check the provider status and ask the gateway administrator to inspect the upstream response if the error persists.',
    ],
    keywords: [
      'upstream_error',
      'invalid upstream response',
      'connection reset',
    ],
  },
  {
    id: '503',
    title: 'Service Unavailable',
    cause:
      'The service is temporarily unavailable or no channel can serve the request.',
    steps: [
      'Wait before retrying, or choose an available model if the error mentions channels.',
    ],
    keywords: ['service_unavailable', 'maintenance', 'overloaded'],
  },
  {
    id: '504',
    title: 'Gateway Timeout',
    cause: 'The gateway waited too long for an upstream response.',
    steps: [
      'Check whether the original request completed before retrying, and reduce the work per request where possible.',
    ],
    keywords: ['gateway_timeout', 'upstream timeout', 'deadline exceeded'],
  },
  {
    id: '522',
    title: 'Cloudflare Connection Timed Out',
    cause:
      'Cloudflare did not get a timely connection or reply from the origin server.',
    steps: [
      'Ask the administrator to check origin availability, DNS records, and firewall rules for Cloudflare traffic.',
    ],
    keywords: [
      'connection timed out',
      'origin connection timeout',
      'cloudflare',
    ],
    sourceUrl:
      'https://developers.cloudflare.com/support/troubleshooting/http-status-codes/cloudflare-5xx-errors/error-522/',
  },
  {
    id: '524',
    title: 'Cloudflare Origin Timeout',
    cause:
      'Cloudflare reached the origin server, but the request or response exceeded a proxy timeout.',
    steps: [
      'Reduce the work per request or use asynchronous jobs where the endpoint supports them.',
    ],
    keywords: ['a timeout occurred', 'proxy read timeout', 'cloudflare'],
    sourceUrl:
      'https://developers.cloudflare.com/support/troubleshooting/http-status-codes/cloudflare-5xx-errors/error-524/',
  },
  {
    id: 'insufficient_user_quota',
    title: 'Insufficient Account Quota',
    cause:
      'The wallet or subscription does not have enough quota for this request.',
    steps: [
      'Check your balance or subscription quota and confirm which billing source the account uses.',
    ],
    keywords: ['insufficient_quota', 'balance', 'wallet', 'subscription quota'],
  },
  {
    id: 'pre_consume_token_quota_failed',
    title: 'API Token Quota Check Failed',
    cause:
      'The gateway could not reserve enough quota on the API token before sending the request.',
    steps: [
      'Check the remaining quota on the specific API token and ask the administrator to review persistent errors.',
    ],
    keywords: ['token quota', 'pre-consume quota', 'token limit'],
  },
  {
    id: 'model_not_found',
    title: 'Model not found',
    cause:
      'The model ID is unknown or no enabled channel serves it for your group.',
    steps: [
      'Verify the exact model ID and ask the administrator to check channel availability for the token group.',
    ],
    keywords: ['no available channel', 'model unavailable', 'distributor'],
  },
  {
    id: 'model_price_error',
    title: 'Model Pricing Error',
    cause:
      'The gateway could not calculate a valid charge for the model and request.',
    steps: [
      'Ask the administrator to check the requested model’s price, ratios, and billing rules.',
    ],
    keywords: ['missing model price', 'model ratio', 'billing configuration'],
  },
  {
    id: 'channel:model_mapped_error',
    title: 'Channel Model Mapping Error',
    cause:
      'The channel failed to map the requested model to its upstream model.',
    steps: [
      'Ask the administrator to check the channel’s model mapping settings and test the upstream model ID.',
    ],
    keywords: ['model mapping', 'model alias', 'upstream model'],
  },
]

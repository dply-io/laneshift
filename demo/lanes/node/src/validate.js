// POST /lane/node/validate: Round3aController::RULES with Laravel's messages, rule order and 422 body.
import { db } from './db.js'
import { reply, clean } from './http.js'

const empty = (v) => v === undefined || v === null || (typeof v === 'string' && !v.trim()) || (Array.isArray(v) && !v.length)
const INT = /^\s*[+-]?(0|[1-9]\d*)\s*$/
const isInt = (v) => (typeof v === 'number' && Number.isInteger(v)) || v === true || (typeof v === 'string' && INT.test(v))
const isNumeric = (v) => typeof v === 'number' || (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v)))
const length = (v) => (Array.isArray(v) || (v && typeof v === 'object') ? Object.keys(v).length : [...String(v === true ? 1 : v === false || v === null ? '' : v)].length)

const strings = (name, value, min, max) => {
  const out = []
  if (typeof value !== 'string') out.push(`The ${name} field must be a string.`)
  const unit = value && typeof value === 'object' ? 'items' : 'characters'
  if (min && length(value) < min) out.push(unit === 'items' ? `The ${name} field must have at least ${min} items.` : `The ${name} field must be at least ${min} characters.`)
  if (max && length(value) > max) out.push(unit === 'items' ? `The ${name} field must not have more than ${max} items.` : `The ${name} field must not be greater than ${max} characters.`)
  return out
}

const EMAIL = /^(?!\.)(?!.*\.\.)[^\s@()<>,;:\\"[\]]+(?<!\.)@(?!\.)[^\s@()<>,;:\\"[\]]+(?<!\.)$/

/** Rules after `required`, per attribute: every failing one adds its message (no bail). */
const RULES = {
  name: (v) => strings('name', v, 3, 40),
  email: (v) => [
    ...(typeof v === 'string' && EMAIL.test(v) ? [] : ['The email field must be a valid email address.']),
    ...(typeof v === 'string' && db.prepare('SELECT 1 FROM users WHERE email = ?').get(v) ? ['The email has already been taken.'] : []),
  ],
  age: (v) => {
    const size = isNumeric(v) ? Number(v) : length(v)
    return [...(isInt(v) ? [] : ['The age field must be an integer.']), ...(size < 18 || size > 120 ? ['The age field must be between 18 and 120.'] : [])]
  },
  password: (v, data) => [...strings('password', v, 8), ...(v === data.password_confirmation ? [] : ['The password field confirmation does not match.'])],
  role: (v) => (['buyer', 'seller'].includes(String(v)) && typeof v !== 'object' ? [] : ['The selected role is invalid.']),
}

export function validate(data) {
  const errors = {}
  const valid = {}
  const add = (key, messages) => messages.length && (errors[key] = messages)
  for (const [key, rules] of Object.entries(RULES)) {
    if (key in data) valid[key] = data[key]
    add(key, empty(data[key]) ? [`The ${key} field is required.`] : rules(data[key], data))
  }
  if ('tos' in data) valid.tos = data.tos
  add('tos', ['yes', 'on', '1', 1, true, 'true'].includes(data.tos) ? [] : ['The tos field must be accepted.'])
  const tags = data.tags
  if ('tags' in data && tags !== '') {
    valid.tags = tags
    const list = tags && typeof tags === 'object'
    add('tags', [...(list ? [] : ['The tags field must be an array.']), ...(length(tags) > 4 && typeof tags !== 'string' ? ['The tags field must not have more than 4 items.'] : [])])
    for (const [i, tag] of list ? Object.entries(tags) : []) {
      if (tag === '') continue
      const ok = (typeof tag === 'string' || typeof tag === 'number') && /^[\p{L}\p{M}\p{N}_-]+$/u.test(String(tag))
      add(`tags.${i}`, [...(ok ? [] : [`The tags.${i} field must only contain letters, numbers, dashes, and underscores.`]), ...(length(tag) > 10 ? [`The tags.${i} field must not be greater than 10 characters.`] : [])])
    }
  }
  return { errors, valid }
}

export function validateForm({ request, response }) {
  const { errors, valid } = validate(clean(request.body()))
  const all = Object.values(errors).flat()
  if (!all.length) return reply(response, { valid: true, validated: valid })
  const more = all.length - 1
  return response.status(422).header('x-served-by', 'node').send({ message: more ? `${all[0]} (and ${more} more error${more === 1 ? '' : 's'})` : all[0], errors })
}

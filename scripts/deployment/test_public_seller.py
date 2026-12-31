import unittest
from public_seller import record, valid_inn


class PublicSellerTest(unittest.TestCase):
    def setUp(self):
        # Synthetic fixture for format and checksum only, not a real seller.
        digits = list(map(int, '9900000000'))
        for weights in ((7, 2, 4, 10, 3, 5, 9, 4, 6, 8), (3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8)):
            digits.append(sum(d*w for d,w in zip(digits,weights)) % 11 % 10)
        self.inn = ''.join(map(str,digits))
        self.args = ('Тестовый Продавец', self.inn, 'seller@example.test')

    def test_phone_optional(self):
        self.assertTrue(valid_inn(self.inn))
        self.assertNotIn('phone', record(*self.args))
        self.assertEqual(record(*self.args, '+10000000000')['phone'], '+10000000000')

    def test_invalid_phone_rejected(self):
        for phone in ('+0', 'javascript:alert(1)', '+1 0000000000'):
            with self.subTest(phone=phone), self.assertRaises(ValueError):
                record(*self.args, phone)


if __name__ == '__main__':
    unittest.main()

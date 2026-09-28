<?php

namespace App\Tests\Functional;

use Symfony\Bundle\FrameworkBundle\Test\WebTestCase;

final class DeleteOrderItemFromCartTest extends WebTestCase
{
    public function testDeletingAnItemRecomputesPaymentState(): void
    {
        $client = static::createClient();

        $client->request('GET', '/ping');
        self::assertResponseIsSuccessful();

        $client->request('DELETE', '/cart/7/items/2');
        self::assertResponseIsSuccessful();

        $payload = json_decode((string) $client->getResponse()->getContent(), true);
        self::assertSame(15660, $payload['total']);
        self::assertSame('awaiting_payment', $payload['payment_state']);
    }
}

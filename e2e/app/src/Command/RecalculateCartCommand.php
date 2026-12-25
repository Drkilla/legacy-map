<?php

namespace App\Command;

use App\Cart\CartService;
use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Console\Command\Command;
use Symfony\Component\Console\Input\InputArgument;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Output\OutputInterface;

#[AsCommand(name: 'app:cart:recalculate')]
final class RecalculateCartCommand extends Command
{
    public function __construct(private CartService $cart)
    {
        parent::__construct();
    }

    protected function configure(): void
    {
        $this->addArgument('orderId', InputArgument::REQUIRED);
    }

    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $order = $this->cart->recalculate((int) $input->getArgument('orderId'));
        $output->writeln(sprintf('order=%d total=%d state=%s', $order->getId(), $order->getTotal(), $order->getPaymentState()));

        return Command::SUCCESS;
    }
}
